package ocr

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"extractor-ocr/internal/domain"
)

// Motor es el contrato del motor OCR; permite sustituirlo en pruebas del service.
type Motor interface {
	// Extraer recibe un PNG ya validado y devuelve texto, confianza y líneas.
	Extraer(ctx context.Context, png []byte) (domain.Resultado, error)
	// Verificar comprueba que el motor y los idiomas configurados estén disponibles.
	Verificar(ctx context.Context) error
}

// Tesseract ejecuta el binario tesseract leyendo la imagen por stdin (sin archivos temporales).
type Tesseract struct {
	Bin     string
	Idiomas string
	Timeout time.Duration
}

type topeEscritura struct {
	w io.Writer
	n int
}

func (t *topeEscritura) Write(p []byte) (int, error) {
	if t.n > 0 {
		m := min(len(p), t.n)
		_, _ = t.w.Write(p[:m])
		t.n -= m
	}
	return len(p), nil
}

func (t *Tesseract) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, t.Bin, args...)
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "OMP_THREAD_LIMIT=1", "LC_ALL=C"}
	if p := os.Getenv("TESSDATA_PREFIX"); p != "" { // vacío rompería la búsqueda de idiomas
		c.Env = append(c.Env, "TESSDATA_PREFIX="+p)
	}
	c.WaitDelay = 2 * time.Second
	return c
}

// Extraer implementa Motor.
func (t *Tesseract) Extraer(ctx context.Context, png []byte) (domain.Resultado, error) {
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()

	var out, errb bytes.Buffer
	c := t.cmd(ctx, "stdin", "stdout", "-l", t.Idiomas, "--psm", "3", "tsv")
	c.Stdin = bytes.NewReader(png)
	c.Stdout = &out
	c.Stderr = &topeEscritura{w: &errb, n: 2048}
	if err := c.Run(); err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return domain.Resultado{}, domain.Envolver(domain.TipoTiempoAgotado, "El procesamiento OCR excedió el tiempo máximo.", err)
		case errors.Is(ctx.Err(), context.Canceled):
			return domain.Resultado{}, domain.Envolver(domain.TipoTiempoAgotado, "El procesamiento OCR fue cancelado.", err)
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return domain.Resultado{}, domain.Envolver(domain.TipoNoProcesable, "El motor OCR no pudo procesar la imagen.", fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String())))
		}
		return domain.Resultado{}, domain.Envolver(domain.TipoInterno, "El motor OCR no está disponible.", err)
	}
	return ParseTSV(&out)
}

// Verificar implementa Motor.
func (t *Tesseract) Verificar(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := t.cmd(ctx, "--list-langs").Output()
	if err != nil {
		return fmt.Errorf("no se pudo ejecutar %q: %w", t.Bin, err)
	}
	disponibles := map[string]bool{}
	for _, l := range strings.Fields(string(out)) {
		disponibles[l] = true
	}
	for _, l := range strings.Split(t.Idiomas, "+") {
		if !disponibles[l] {
			return fmt.Errorf("el idioma OCR %q no está instalado", l)
		}
	}
	return nil
}

type linea struct {
	texto []string
	suma  float64
	n     int
}

// ParseTSV convierte la salida "tsv" de Tesseract en texto, bloques por línea y confianza promedio (0..1).
func ParseTSV(r io.Reader) (domain.Resultado, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4<<20)

	var orden []string
	lineas := map[string]*linea{}
	var suma float64
	var palabras int

	primera := true
	for sc.Scan() {
		if primera {
			primera = false
			continue // encabezado
		}
		c := strings.Split(sc.Text(), "\t")
		if len(c) < 12 || c[0] != "5" {
			continue // solo nivel 5 (palabras)
		}
		conf, err := strconv.ParseFloat(c[10], 64)
		if err != nil || conf < 0 {
			continue
		}
		txt := limpiar(c[11])
		if strings.TrimSpace(txt) == "" {
			continue
		}
		clave := c[2] + "/" + c[3] + "/" + c[4]
		l, ok := lineas[clave]
		if !ok {
			l = &linea{}
			lineas[clave] = l
			orden = append(orden, clave)
		}
		l.texto = append(l.texto, txt)
		l.suma += conf
		l.n++
		suma += conf
		palabras++
	}
	if err := sc.Err(); err != nil {
		return domain.Resultado{}, domain.Envolver(domain.TipoNoProcesable, "La salida del motor OCR es ilegible.", err)
	}

	res := domain.Resultado{Bloques: []domain.Bloque{}}
	textos := make([]string, 0, len(orden))
	for i, k := range orden {
		l := lineas[k]
		t := strings.Join(l.texto, " ")
		textos = append(textos, t)
		res.Bloques = append(res.Bloques, domain.Bloque{Linea: i + 1, Texto: t, Confianza: redondear(l.suma / float64(l.n) / 100)})
	}
	res.Texto = strings.Join(textos, "\n")
	if palabras > 0 {
		res.Confianza = redondear(suma / float64(palabras) / 100)
	}
	return res, nil
}

// limpiar elimina NUL porque PostgreSQL no los admite, caracteres de control y UTF-8 inválido.
func limpiar(s string) string {
	s = strings.ToValidUTF8(s, "")
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func redondear(v float64) float64 {
	v = math.Round(v*10000) / 10000
	return math.Min(1, math.Max(0, v))
}
