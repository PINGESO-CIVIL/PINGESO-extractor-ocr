package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/api"
)

func getListarExtracciones(t *testing.T, cli *http.Client, baseURL, token string, q url.Values) (int, []api.ExtraccionResponse) {
	t.Helper()
	u := baseURL + "/api/v1/extracciones"
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	var lista []api.ExtraccionResponse
	if err := json.NewDecoder(resp.Body).Decode(&lista); err != nil {
		t.Fatalf("decodificar lista: %v", err)
	}
	return resp.StatusCode, lista
}

func TestE2EGoldenYFechas(t *testing.T) {
	env := iniciarEntorno(t, opcionesEntorno{})
	factura := cargarFacturaPrueba(t)
	docID := uuid.New()
	env.Boveda.RegistrarDocumento(docID, factura)

	tokOperador := env.Claves.Token(t, "u-golden-op", "operador")
	tokConsulta := env.Claves.Token(t, "u-golden-cons", "consulta")

	inicioVentana := time.Now().UTC().Add(-time.Minute)

	// Paso 1: imagen directa.
	r1, b1 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:         tokOperador,
		NombreArchivo: "factura.png",
		Imagen:        factura,
	})
	var e1 api.ExtraccionResponse
	if err := json.Unmarshal(b1, &e1); err != nil {
		t.Fatalf("paso 1 decode: %v (body: %s)", err, string(b1))
	}

	// Paso 2: referencia PT7 con Idempotency-Key.
	const claveGolden = "idem-golden-e2e-001"
	r2, b2 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:          tokOperador,
		IdempotencyKey: claveGolden,
		DocumentoID:    docID.String(),
	})
	var e2 api.ExtraccionResponse
	if err := json.Unmarshal(b2, &e2); err != nil {
		t.Fatalf("paso 2 decode: %v (body: %s)", err, string(b2))
	}
	descargasP2, enviosP2 := env.Boveda.Descargas(), env.Boveda.Envios()

	// Paso 3: replay idempotente.
	r3, b3 := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:          tokOperador,
		IdempotencyKey: claveGolden,
		DocumentoID:    docID.String(),
	})
	var e3 api.ExtraccionResponse
	if err := json.Unmarshal(b3, &e3); err != nil {
		t.Fatalf("paso 3 decode: %v (body: %s)", err, string(b3))
	}

	// Paso 4: archivo no imagen (415).
	r4, _ := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:         tokOperador,
		NombreArchivo: "invalido.txt",
		Imagen:        []byte("no es una imagen"),
	})

	// Paso 5: rol consulta sin permiso para POST (403).
	r5, _ := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:         tokConsulta,
		NombreArchivo: "factura.png",
		Imagen:        factura,
	})

	finVentana := time.Now().UTC().Add(time.Minute)

	// Paso 6: consulta en ventana actual (debe devolver 2 en cualquier TZ).
	s6, l6 := getListarExtracciones(t, env.HTTP, env.BaseURL, tokConsulta, url.Values{
		"estado": {"completado"},
		"desde":  {inicioVentana.Format(time.RFC3339)},
		"hasta":  {finVentana.Format(time.RFC3339)},
		"limite": {"10"},
	})

	// Paso 7: consulta en ventana futura (debe devolver 0).
	s7, l7 := getListarExtracciones(t, env.HTTP, env.BaseURL, tokConsulta, url.Values{
		"estado": {"completado"},
		"desde":  {finVentana.Add(time.Hour).Format(time.RFC3339)},
		"hasta":  {finVentana.Add(2 * time.Hour).Format(time.RFC3339)},
		"limite": {"10"},
	})

	// Paso 8: paginación limite=1, desplazamiento=1.
	s8, l8 := getListarExtracciones(t, env.HTTP, env.BaseURL, tokConsulta, url.Values{
		"estado":         {"completado"},
		"limite":         {"1"},
		"desplazamiento": {"1"},
	})

	// Paso 9: auditoría en PostgreSQL real.
	var totalAuditoria int
	if err := env.Pool.QueryRow(context.Background(), `SELECT count(*) FROM auditoria WHERE entidad_id IN ($1, $2)`, e1.ID, e2.ID).Scan(&totalAuditoria); err != nil {
		t.Fatalf("consultar auditoría: %v", err)
	}

	siNo := func(ok bool) string {
		if ok {
			return "si"
		}
		return "no"
	}

	var reporte strings.Builder
	reporte.WriteString("# Reporte E2E Determinista — Extractor OCR (PT5)\n\n")
	reporte.WriteString("| Paso | Operación | Estado HTTP | Resultado |\n")
	reporte.WriteString("| :--- | :--- | :---: | :--- |\n")
	fmt.Fprintf(&reporte, "| 1 | `POST /api/v1/extracciones` (imagen directa) | %d | estado=%s, archivo=%s, texto=%s, bloques=%s |\n",
		r1.StatusCode, e1.Estado, e1.NombreArchivo, siNo(e1.TextoExtraido != ""), siNo(len(e1.Bloques) > 0))
	fmt.Fprintf(&reporte, "| 2 | `POST /api/v1/extracciones` (referencia PT7) | %d | estado=%s, descargas_pt7=%d, envios_pt7=%d |\n",
		r2.StatusCode, e2.Estado, descargasP2, enviosP2)
	fmt.Fprintf(&reporte, "| 3 | `POST /api/v1/extracciones` (replay idempotente) | %d | replayed=%s, mismo_id=%t, envios_pt7=%d |\n",
		r3.StatusCode, r3.Header.Get("Idempotent-Replayed"), e3.ID == e2.ID, env.Boveda.Envios())
	fmt.Fprintf(&reporte, "| 4 | `POST /api/v1/extracciones` (archivo no imagen) | %d | problem_json=%t |\n",
		r4.StatusCode, strings.HasPrefix(r4.Header.Get("Content-Type"), api.ContentTypeProblem))
	fmt.Fprintf(&reporte, "| 5 | `POST /api/v1/extracciones` (rol consulta sin permiso) | %d | problem_json=%t |\n",
		r5.StatusCode, strings.HasPrefix(r5.Header.Get("Content-Type"), api.ContentTypeProblem))
	fmt.Fprintf(&reporte, "| 6 | `GET /api/v1/extracciones` (ventana actual, completado) | %d | cantidad=%d |\n", s6, len(l6))
	fmt.Fprintf(&reporte, "| 7 | `GET /api/v1/extracciones` (ventana futura) | %d | cantidad=%d |\n", s7, len(l7))
	fmt.Fprintf(&reporte, "| 8 | `GET /api/v1/extracciones` (paginación limite=1, offset=1) | %d | cantidad=%d |\n", s8, len(l8))
	fmt.Fprintf(&reporte, "| 9 | Auditoría en PostgreSQL real | ok | registros_auditoria_ok=%t |\n", totalAuditoria >= 2)

	goldenBytes, err := os.ReadFile("testdata/flujo_extracciones.golden.md")
	if err != nil {
		t.Fatalf("leer golden: %v", err)
	}
	got := strings.ReplaceAll(reporte.String(), "\r\n", "\n")
	want := strings.ReplaceAll(string(goldenBytes), "\r\n", "\n")
	if got != want {
		t.Fatalf("el reporte E2E difiere del golden.\n--- OBTENIDO ---\n%s\n--- ESPERADO ---\n%s", got, want)
	}
}
