package ocr

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"extractor-ocr/internal/domain"
)

func generar(t *testing.T, w, h int, enc func(*bytes.Buffer, image.Image) error) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(1, 1, color.Gray{0})
	var b bytes.Buffer
	if err := enc(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func tipo(err error) domain.Tipo { return domain.TipoDe(err) }

func TestPrepararFormatos(t *testing.T) {
	// WEBP lossless mínimo de 1x1 (no hay codificador WEBP en la librería estándar).
	webp, _ := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	casos := map[string][]byte{
		"image/png":  generar(t, 20, 10, func(b *bytes.Buffer, i image.Image) error { return png.Encode(b, i) }),
		"image/jpeg": generar(t, 20, 10, func(b *bytes.Buffer, i image.Image) error { return jpeg.Encode(b, i, nil) }),
		"image/tiff": generar(t, 20, 10, func(b *bytes.Buffer, i image.Image) error { return tiff.Encode(b, i, nil) }),
		"image/webp": webp,
	}
	for mime, datos := range casos {
		t.Run(mime, func(t *testing.T) {
			if got := TipoMIME(datos); got != mime {
				t.Fatalf("TipoMIME = %q", got)
			}
			img, err := Preparar(datos)
			if err != nil {
				t.Fatalf("Preparar: %v", err)
			}
			if img.MIME != mime || img.Ancho <= 0 || !bytes.HasPrefix(img.PNG, []byte("\x89PNG")) {
				t.Fatalf("imagen inesperada: %+v", img)
			}
		})
	}
}

func TestPrepararRechazos(t *testing.T) {
	buena := generar(t, 20, 10, func(b *bytes.Buffer, i image.Image) error { return png.Encode(b, i) })
	casos := map[string]struct {
		datos []byte
		want  domain.Tipo
	}{
		"vacía":          {nil, domain.TipoNoProcesable},
		"texto plano":    {[]byte("hola mundo, esto no es una imagen"), domain.TipoFormatoNoSoportado},
		"ejecutable":     {append([]byte("MZ"), make([]byte, 64)...), domain.TipoFormatoNoSoportado},
		"png truncado":   {buena[:len(buena)/2], domain.TipoNoProcesable},
		"png solo firma": {[]byte("\x89PNG\r\n\x1a\n"), domain.TipoNoProcesable},
		"jpeg basura":    {append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, 20)...), domain.TipoNoProcesable},
	}
	for n, c := range casos {
		t.Run(n, func(t *testing.T) {
			if _, err := Preparar(c.datos); tipo(err) != c.want {
				t.Fatalf("tipo = %v (%v), se esperaba %v", tipo(err), err, c.want)
			}
		})
	}
}

func TestPrepararDimensionesExcesivas(t *testing.T) {
	// PNG válido de 6000x6000 (36 MP > 25 MP) construido a mano: cabecera + IHDR; DecodeConfig basta.
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8)))
	datos := b.Bytes()
	// Reemplaza ancho y alto del IHDR (offset 16..24) y recalcula el CRC no es necesario para DecodeConfig.
	datos[16], datos[17], datos[18], datos[19] = 0, 0, 0x17, 0x70
	datos[20], datos[21], datos[22], datos[23] = 0, 0, 0x17, 0x70
	if _, err := Preparar(datos); tipo(err) != domain.TipoNoProcesable {
		t.Fatalf("debe rechazar dimensiones excesivas: %v", err)
	}
}

const tsvEjemplo = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
	"1\t1\t0\t0\t0\t0\t0\t0\t100\t100\t-1\t\n" +
	"4\t1\t1\t1\t1\t0\t0\t0\t50\t10\t-1\t\n" +
	"5\t1\t1\t1\t1\t1\t0\t0\t20\t10\t96.5\tFACTURA\n" +
	"5\t1\t1\t1\t1\t2\t25\t0\t20\t10\t93.5\t1234\n" +
	"5\t1\t1\t1\t2\t1\t0\t20\t20\t10\t90\tTOTAL\n" +
	"5\t1\t1\t1\t2\t2\t25\t20\t20\t10\t-1\t\n" +
	"5\t1\t1\t1\t2\t3\t25\t20\t20\t10\t80\ta\x00b\n"

func TestParseTSV(t *testing.T) {
	r, err := ParseTSV(strings.NewReader(tsvEjemplo))
	if err != nil {
		t.Fatal(err)
	}
	if r.Texto != "FACTURA 1234\nTOTAL ab" {
		t.Fatalf("texto = %q", r.Texto)
	}
	if len(r.Bloques) != 2 || r.Bloques[0].Linea != 1 || r.Bloques[0].Confianza != 0.95 || r.Bloques[1].Confianza != 0.85 {
		t.Fatalf("bloques = %+v", r.Bloques)
	}
	if r.Confianza != 0.9 {
		t.Fatalf("confianza = %v", r.Confianza)
	}
}

func TestParseTSVVacio(t *testing.T) {
	r, err := ParseTSV(strings.NewReader("level\tpage_num\n"))
	if err != nil || r.Texto != "" || r.Confianza != 0 || r.Bloques == nil || len(r.Bloques) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

func script(t *testing.T, cuerpo string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tess.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+cuerpo+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTesseractFalsoExito(t *testing.T) {
	bin := script(t, `printf 'level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n5\t1\t1\t1\t1\t1\t0\t0\t1\t1\t90\tHOLA\n'`)
	m := &Tesseract{Bin: bin, Idiomas: "eng", Timeout: 5 * time.Second}
	r, err := m.Extraer(context.Background(), []byte("png"))
	if err != nil || r.Texto != "HOLA" || r.Confianza != 0.9 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestTesseractErrores(t *testing.T) {
	ctx := context.Background()
	casos := map[string]struct {
		bin  string
		want domain.Tipo
	}{
		"timeout":      {script(t, "sleep 5"), domain.TipoTiempoAgotado},
		"exit != 0":    {script(t, "echo 'Error in pixRead' >&2; exit 1"), domain.TipoNoProcesable},
		"no instalado": {"/no/existe/tesseract", domain.TipoInterno},
	}
	for n, c := range casos {
		t.Run(n, func(t *testing.T) {
			m := &Tesseract{Bin: c.bin, Idiomas: "eng", Timeout: 300 * time.Millisecond}
			if _, err := m.Extraer(ctx, []byte("png")); tipo(err) != c.want {
				t.Fatalf("tipo = %v (%v)", tipo(err), err)
			}
		})
	}
	// Cancelación del cliente
	m := &Tesseract{Bin: script(t, "sleep 5"), Idiomas: "eng", Timeout: 5 * time.Second}
	cctx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if _, err := m.Extraer(cctx, []byte("png")); tipo(err) != domain.TipoTiempoAgotado {
		t.Fatalf("cancelación: %v", err)
	}
}

func TestTesseractVerificar(t *testing.T) {
	ok := &Tesseract{Bin: script(t, `printf 'List of available languages (2):\nspa\neng\n'`), Idiomas: "spa+eng", Timeout: time.Second}
	if err := ok.Verificar(context.Background()); err != nil {
		t.Fatal(err)
	}
	falta := &Tesseract{Bin: script(t, `printf 'List of available languages (1):\neng\n'`), Idiomas: "spa+eng", Timeout: time.Second}
	if err := falta.Verificar(context.Background()); err == nil || !strings.Contains(err.Error(), "spa") {
		t.Fatalf("debe indicar el idioma faltante: %v", err)
	}
	if err := (&Tesseract{Bin: "/no/existe", Idiomas: "eng"}).Verificar(context.Background()); err == nil {
		t.Fatal("debe fallar si el binario no existe")
	}
}

// Prueba con el Tesseract real instalado (se omite si no está).
func TestTesseractReal(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("tesseract no instalado")
	}
	b, err := os.ReadFile("../../e2e/testdata/factura.png")
	if err != nil {
		t.Fatal(err)
	}
	img, err := Preparar(b)
	if err != nil {
		t.Fatal(err)
	}
	m := &Tesseract{Bin: "tesseract", Idiomas: "eng", Timeout: 20 * time.Second}
	if err := m.Verificar(context.Background()); err != nil {
		t.Skipf("tesseract sin idioma eng: %v", err)
	}
	r, err := m.Extraer(context.Background(), img.PNG)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToUpper(r.Texto), "FACTURA") || len(r.Bloques) < 2 || r.Confianza < 0.5 {
		t.Fatalf("resultado inesperado: %+v", r)
	}
}
