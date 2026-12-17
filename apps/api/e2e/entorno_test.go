package e2e_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"extractor-ocr/internal/app"
	"extractor-ocr/internal/config"
	"extractor-ocr/internal/testutil"
)

const origenPrueba = "http://localhost:5150"

// mockBoveda simula la API de Bóveda Documental (PT7) para las pruebas E2E.
type mockBoveda struct {
	Server *httptest.Server

	mu              sync.Mutex
	documentos      map[uuid.UUID][]byte
	statusDescarga  int
	statusEnvio     int
	retardoDescarga time.Duration
	retardoEnvio    time.Duration
	descargas       atomic.Int64
	envios          atomic.Int64
}

func nuevoMockBoveda(t *testing.T) *mockBoveda {
	t.Helper()
	m := &mockBoveda{
		documentos:     make(map[uuid.UUID][]byte),
		statusDescarga: http.StatusOK,
		statusEnvio:    http.StatusOK,
	}
	m.Server = httptest.NewServer(http.HandlerFunc(m.servir))
	t.Cleanup(m.Server.Close)
	return m
}

func (m *mockBoveda) RegistrarDocumento(id uuid.UUID, contenido []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.documentos[id] = append([]byte(nil), contenido...)
}

func (m *mockBoveda) ConfigurarEnvio(status int, retardo time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusEnvio = status
	m.retardoEnvio = retardo
}

func (m *mockBoveda) ConfigurarDescarga(status int, retardo time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusDescarga = status
	m.retardoDescarga = retardo
}

func (m *mockBoveda) Envios() int64    { return m.envios.Load() }
func (m *mockBoveda) Descargas() int64 { return m.descargas.Load() }

func (m *mockBoveda) servir(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/documentos/") && strings.HasSuffix(r.URL.Path, "/contenido") {
		m.descargas.Add(1)
		m.mu.Lock()
		status := m.statusDescarga
		retardo := m.retardoDescarga
		idStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/documentos/"), "/contenido")
		id, err := uuid.Parse(idStr)
		doc, ok := m.documentos[id]
		m.mu.Unlock()

		if retardo > 0 {
			select {
			case <-time.After(retardo):
			case <-r.Context().Done():
				return
			}
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		if err != nil || !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="factura.png"`)
		_ = json.NewEncoder(w).Encode(base64.StdEncoding.EncodeToString(doc))
		return
	}

	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/documentos/") && strings.HasSuffix(r.URL.Path, "/extraccion") {
		m.envios.Add(1)
		m.mu.Lock()
		status := m.statusEnvio
		retardo := m.retardoEnvio
		m.mu.Unlock()

		if retardo > 0 {
			select {
			case <-time.After(retardo):
			case <-r.Context().Done():
				return
			}
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}

	w.WriteHeader(http.StatusNotFound)
}

func exigirTesseract(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("tesseract no instalado: ejecuta los e2e en Docker o CI")
	}
}

// entornoE2E agrupa la API ensamblada sobre PostgreSQL real, JWKS y mock de Bóveda.
type entornoE2E struct {
	BaseURL string
	DBURL   string
	Pool    *pgxpool.Pool
	Claves  *testutil.Claves
	Boveda  *mockBoveda
	HTTP    *http.Client
}

type opcionesEntorno struct {
	httpTimeout time.Duration
	maxUpload   int64
}

func iniciarEntorno(t *testing.T, opts opcionesEntorno) *entornoE2E {
	t.Helper()
	exigirTesseract(t)

	dbURL := testutil.BaseDatos(t)
	claves := testutil.NuevasClaves(t, "k-e2e-1")
	jwksSrv := testutil.ServidorJWKS(t, claves)
	bov := nuevoMockBoveda(t)

	if opts.httpTimeout == 0 {
		opts.httpTimeout = 5 * time.Second
	}
	if opts.maxUpload == 0 {
		opts.maxUpload = config.MaxUploadBytesTope
	}

	env := map[string]string{
		"API_ENV":             config.EntornoTest,
		"API_PORT":            "8080",
		"DATABASE_URL":        dbURL,
		"FRONTEND_URL":        origenPrueba,
		"AUTH_JWKS_URL":       jwksSrv.URL,
		"BOVEDA_URL":          bov.Server.URL,
		"HTTP_CLIENT_TIMEOUT": opts.httpTimeout.String(),
		"MAX_UPLOAD_BYTES":    strconv.FormatInt(opts.maxUpload, 10),
		"LOG_LEVEL":           "error",
	}
	cfg, err := config.Load(func(k string) string { return env[k] }, "e2e-test")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	a, err := app.Nueva(context.Background(), cfg, log)
	if err != nil {
		t.Fatalf("app.Nueva: %v", err)
	}
	t.Cleanup(a.Close)

	srv := httptest.NewServer(a.Handler)
	t.Cleanup(srv.Close)

	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)

	return &entornoE2E{
		BaseURL: srv.URL,
		DBURL:   dbURL,
		Pool:    pool,
		Claves:  claves,
		Boveda:  bov,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

func puertoLibre(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("puertoLibre: %v", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// iniciarBinarioReal compila el binario real de apps/api y lo levanta en un puerto local libre.
// Si GOCOVERDIR está definida, compila con `go build -cover` y cierra con SIGTERM para volcar cobertura.
func iniciarBinarioReal(t *testing.T, dbURL, jwksURL, bovedaURL string) string {
	t.Helper()
	exigirTesseract(t)

	bin := filepath.Join(t.TempDir(), "extractor-ocr")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	coverDir := os.Getenv("GOCOVERDIR")
	args := []string{"build"}
	if coverDir != "" {
		args = append(args, "-cover")
	}
	args = append(args, "-o", bin, "../cmd/api")
	build := exec.Command("go", args...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build binario real: %v\n%s", err, out)
	}

	puerto := puertoLibre(t)
	var logs bytes.Buffer
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"API_ENV=test",
		"API_PORT="+strconv.Itoa(puerto),
		"DATABASE_URL="+dbURL,
		"FRONTEND_URL="+origenPrueba,
		"AUTH_JWKS_URL="+jwksURL,
		"BOVEDA_URL="+bovedaURL,
		"LOG_LEVEL=info",
	)
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("arrancar binario real: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process == nil {
			return
		}
		if runtime.GOOS != "windows" {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			hecho := make(chan struct{})
			go func() {
				_, _ = cmd.Process.Wait()
				close(hecho)
			}()
			select {
			case <-hecho:
				return
			case <-time.After(5 * time.Second):
			}
		}
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", puerto)
	cli := &http.Client{Timeout: 2 * time.Second}
	limite := time.Now().Add(15 * time.Second)
	for time.Now().Before(limite) {
		resp, err := cli.Get(baseURL + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return baseURL
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("el binario real no respondió /healthz a tiempo.\nLogs:\n%s", logs.String())
	return ""
}
