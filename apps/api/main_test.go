package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"extractor-ocr/internal/testutil"
)

func puertoLibre(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func exigirTesseract(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("tesseract no instalado")
	}
}

func entorno(urlDB, puerto string, extra map[string]string) func(string) string {
	m := map[string]string{
		"API_ENV": "dev", "API_PORT": puerto, "DATABASE_URL": urlDB,
		"FRONTEND_URL": "http://localhost:5150", "AUTH_DEV_BYPASS": "true",
		"OCR_LANGS": "eng", "LOG_LEVEL": "error",
	}
	for k, v := range extra {
		m[k] = v
	}
	return func(k string) string { return m[k] }
}

func TestNuevoLoggerRespetaElNivel(t *testing.T) {
	if !nuevoLogger("debug").Enabled(context.Background(), -4) {
		t.Fatal("debug debe habilitar el nivel DEBUG")
	}
	if nuevoLogger("error").Enabled(context.Background(), 0) {
		t.Fatal("error no debe habilitar el nivel INFO")
	}
	// Un nivel ilegible cae al nivel por defecto (INFO) en lugar de fallar.
	if !nuevoLogger("???").Enabled(context.Background(), 0) {
		t.Fatal("un nivel inválido debe usar INFO")
	}
}

func TestUrlSaludUsaElPuertoPorDefecto(t *testing.T) {
	if got := urlSalud(""); got != "http://127.0.0.1:8080/healthz" {
		t.Fatalf("urlSalud(\"\") = %q", got)
	}
	if got := urlSalud("5151"); got != "http://127.0.0.1:5151/healthz" {
		t.Fatalf("urlSalud(5151) = %q", got)
	}
}

func puertoDe(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

func TestHealthcheck(t *testing.T) {
	sano := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer sano.Close()
	if got := healthcheck(puertoDe(t, sano)); got != 0 {
		t.Fatalf("servicio sano: código = %d", got)
	}

	enfermo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer enfermo.Close()
	if got := healthcheck(puertoDe(t, enfermo)); got != 1 {
		t.Fatalf("servicio con 503: código = %d", got)
	}

	if got := healthcheck(puertoLibre(t)); got != 1 {
		t.Fatalf("sin servicio escuchando: código = %d", got)
	}
}

func TestRunConConfiguracionInvalidaDevuelve2(t *testing.T) {
	if got := run(context.Background(), func(string) string { return "" }); got != 2 {
		t.Fatalf("código = %d, esperado 2", got)
	}
}

func TestRunSinMotorOCRDevuelve1(t *testing.T) {
	env := entorno("postgres://postgres:postgres@127.0.0.1:1/x?sslmode=disable", puertoLibre(t),
		map[string]string{"TESSERACT_BIN": "/no/existe/tesseract"})
	if got := run(context.Background(), env); got != 1 {
		t.Fatalf("código = %d, esperado 1", got)
	}
}

func TestRunArrancaYSeDetieneAlCancelarElContexto(t *testing.T) {
	exigirTesseract(t)
	urlDB := testutil.BaseDatos(t)
	puerto := puertoLibre(t)

	// Una extracción abandonada hace que el arranque la recupere (rama de aviso).
	pool, err := pgxpool.New(context.Background(), urlDB)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(context.Background(), `INSERT INTO extracciones
		(nombre_archivo, tipo_mime, tamano_bytes, sha256, creado_por, fecha_actualizacion)
		VALUES ('vieja.png', 'image/png', 1, repeat('a', 64), 'ana', now() - interval '2 hours')`)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancelar := context.WithCancel(context.Background())
	codigo := make(chan int, 1)
	go func() { codigo <- run(ctx, entorno(urlDB, puerto, nil)) }()

	arriba := false
	for fin := time.Now().Add(15 * time.Second); time.Now().Before(fin); time.Sleep(100 * time.Millisecond) {
		if healthcheck(puerto) == 0 {
			arriba = true
			break
		}
	}
	if !arriba {
		cancelar()
		t.Fatal("el servicio no quedó disponible a tiempo")
	}

	var estado string
	if err := pool.QueryRow(context.Background(), `SELECT estado FROM extracciones WHERE nombre_archivo = 'vieja.png'`).Scan(&estado); err != nil || estado != "fallido" {
		t.Fatalf("la extracción abandonada debía quedar fallida: estado=%q err=%v", estado, err)
	}

	cancelar()
	select {
	case c := <-codigo:
		if c != 0 {
			t.Fatalf("código = %d, esperado 0 tras un cierre ordenado", c)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("el servicio no se detuvo al cancelar el contexto")
	}
}

func TestRunConPuertoOcupadoDevuelve1(t *testing.T) {
	exigirTesseract(t)
	urlDB := testutil.BaseDatos(t)

	ocupado, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ocupado.Close()
	puerto := strconv.Itoa(ocupado.Addr().(*net.TCPAddr).Port)

	if got := run(context.Background(), entorno(urlDB, puerto, nil)); got != 1 {
		t.Fatalf("código = %d, esperado 1 con el puerto ocupado", got)
	}
}
