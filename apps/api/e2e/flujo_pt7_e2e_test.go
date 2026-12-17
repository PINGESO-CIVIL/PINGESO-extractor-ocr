package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"testing"

	"github.com/google/uuid"

	"extractor-ocr/internal/api"
	"extractor-ocr/internal/httpx"
)

type peticionExtraccion struct {
	Token          string
	IdempotencyKey string
	RequestID      string
	DocumentoID    string
	NombreArchivo  string
	ContentType    string
	Imagen         []byte
}

func postMultipartExtraccion(t *testing.T, cli *http.Client, baseURL string, p peticionExtraccion) (*http.Response, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if p.DocumentoID != "" {
		if err := mw.WriteField("documento_id", p.DocumentoID); err != nil {
			t.Fatal(err)
		}
	}
	if p.Imagen != nil {
		nombre := p.NombreArchivo
		if nombre == "" {
			nombre = "factura.png"
		}
		ct := p.ContentType
		if ct == "" {
			ct = "image/png"
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="imagen"; filename="%s"`, nombre))
		h.Set("Content-Type", ct)
		fw, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(p.Imagen); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/extracciones", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if p.Token != "" {
		req.Header.Set("Authorization", "Bearer "+p.Token)
	}
	if p.IdempotencyKey != "" {
		req.Header.Set("Idempotency-Key", p.IdempotencyKey)
	}
	if p.RequestID != "" {
		req.Header.Set(httpx.HeaderRequestID, p.RequestID)
	}

	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func cargarFacturaPrueba(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/factura.png")
	if err != nil {
		t.Fatalf("leer testdata/factura.png: %v", err)
	}
	return b
}

func TestE2EFlujoEncadenadoPT7OCRAuditoria(t *testing.T) {
	env := iniciarEntorno(t, opcionesEntorno{})
	factura := cargarFacturaPrueba(t)
	docID := uuid.New()
	env.Boveda.RegistrarDocumento(docID, factura)

	tokOperador := env.Claves.Token(t, "u-operador-e2e", "operador")
	tokConsulta := env.Claves.Token(t, "u-consulta-e2e", "consulta")
	reqID := "req-e2e-flujo-001"

	resp, body := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:          tokOperador,
		IdempotencyKey: "clave-00000001",
		RequestID:      reqID,
		DocumentoID:    docID.String(),
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/extracciones status=%d, esperado 201 (body: %s)", resp.StatusCode, string(body))
	}
	if got := resp.Header.Get(httpx.HeaderRequestID); got != reqID {
		t.Fatalf("X-Request-Id=%q, esperado %q", got, reqID)
	}

	var creada api.ExtraccionResponse
	if err := json.Unmarshal(body, &creada); err != nil {
		t.Fatalf("decodificar respuesta: %v", err)
	}
	if creada.Estado != "completado" {
		t.Fatalf("estado=%q, esperado completado", creada.Estado)
	}
	if creada.DocumentoID == nil || *creada.DocumentoID != docID {
		t.Fatalf("documento_id=%v, esperado %s", creada.DocumentoID, docID)
	}
	if creada.NombreArchivo != "factura.png" {
		t.Fatalf("nombre_archivo=%q, esperado factura.png", creada.NombreArchivo)
	}
	if creada.TextoExtraido == "" || len(creada.Bloques) == 0 || creada.ConfianzaPromedio == nil {
		t.Fatalf("OCR no extrajo contenido válido: %+v", creada)
	}
	if loc, want := resp.Header.Get("Location"), "/api/v1/extracciones/"+creada.ID.String(); loc != want {
		t.Fatalf("Location=%q, esperado %q", loc, want)
	}
	if env.Boveda.Descargas() != 1 || env.Boveda.Envios() != 1 {
		t.Fatalf("llamadas PT7: descargas=%d envios=%d, esperado 1 y 1", env.Boveda.Descargas(), env.Boveda.Envios())
	}

	// Verificar lectura por rol consulta sobre GET /api/v1/extracciones/{id}.
	getReq, err := http.NewRequest(http.MethodGet, env.BaseURL+"/api/v1/extracciones/"+creada.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	getReq.Header.Set("Authorization", "Bearer "+tokConsulta)
	getResp, err := env.HTTP.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(getResp.Body)
		t.Fatalf("GET /api/v1/extracciones/{id} status=%d, esperado 200 (body: %s)", getResp.StatusCode, string(b))
	}
	var obtenida api.ExtraccionResponse
	if err := json.NewDecoder(getResp.Body).Decode(&obtenida); err != nil {
		t.Fatal(err)
	}
	if obtenida.ID != creada.ID || obtenida.TextoExtraido != creada.TextoExtraido {
		t.Fatalf("GET devolvió datos distintos: %+v vs %+v", obtenida, creada)
	}

	// Verificar persistencia en la tabla de auditoría en PostgreSQL real.
	var totalAuditoria int
	err = env.Pool.QueryRow(
		context.Background(),
		`SELECT count(*) FROM auditoria WHERE entidad_id = $1 AND actor = $2 AND request_id = $3`,
		creada.ID, "u-operador-e2e", reqID,
	).Scan(&totalAuditoria)
	if err != nil {
		t.Fatalf("consultar auditoria: %v", err)
	}
	if totalAuditoria == 0 {
		t.Fatalf("se esperaba al menos un registro en auditoria para entidad_id=%s actor=u-operador-e2e request_id=%s", creada.ID, reqID)
	}
}
