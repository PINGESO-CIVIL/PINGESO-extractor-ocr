package handler

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/api"
	"extractor-ocr/internal/auth"
	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/service"
)

type casosHumaStub struct {
	crear  func(context.Context, domain.Actor, service.ParamsCrear) (service.ResultadoCrear, error)
	listar func(context.Context, domain.FiltroExtracciones) ([]domain.Extraccion, error)
}

func (s *casosHumaStub) Crear(ctx context.Context, actor domain.Actor, params service.ParamsCrear) (service.ResultadoCrear, error) {
	if s.crear != nil {
		return s.crear(ctx, actor, params)
	}
	return service.ResultadoCrear{}, nil
}

func (*casosHumaStub) Obtener(context.Context, uuid.UUID) (domain.Extraccion, error) {
	return domain.Extraccion{}, nil
}

func (s *casosHumaStub) Listar(ctx context.Context, filtro domain.FiltroExtracciones) ([]domain.Extraccion, error) {
	if s.listar != nil {
		return s.listar(ctx, filtro)
	}
	return nil, nil
}

func (*casosHumaStub) Listo(context.Context) error { return nil }

func TestRegistrarAPIExponeOperacionesHuma(t *testing.T) {
	h := &Handler{MaxUpload: 10 << 20}
	spec := h.RegistrarAPI(http.NewServeMux(), "").OpenAPI()

	if spec.Info.Contact == nil || spec.Info.Contact.Name != "Grupo 5 - PINGESO DAS" {
		t.Fatalf("contacto OpenAPI = %+v", spec.Info.Contact)
	}
	if !strings.Contains(spec.Info.Description, "Paquete de Trabajo 5 (Grupo 5)") {
		t.Fatalf("descripción OpenAPI = %q", spec.Info.Description)
	}

	listar := spec.Paths["/api/v1/extracciones"].Get
	if listar == nil || listar.OperationID != "listar-extracciones" {
		t.Fatal("no se registró GET /api/v1/extracciones")
	}
	if listar.Extensions["x-permiso"] != api.PermisoLeer {
		t.Fatalf("x-permiso de listado = %v", listar.Extensions["x-permiso"])
	}

	crear := spec.Paths["/api/v1/extracciones"].Post
	if crear == nil || crear.RequestBody == nil {
		t.Fatal("no se registró POST /api/v1/extracciones con cuerpo")
	}
	if _, ok := crear.RequestBody.Content["multipart/form-data"]; !ok {
		t.Fatal("la creación no declara multipart/form-data")
	}
	if crear.Extensions["x-permiso"] != api.PermisoOperar {
		t.Fatalf("x-permiso de creación = %v", crear.Extensions["x-permiso"])
	}
	obtener := spec.Paths["/api/v1/extracciones/{id}"]
	if obtener == nil || obtener.Get == nil {
		t.Fatal("no se registró GET /api/v1/extracciones/{id}")
	}
}

func TestRutasHumaListaConFiltros(t *testing.T) {
	var filtro domain.FiltroExtracciones
	casos := &casosHumaStub{
		listar: func(_ context.Context, recibido domain.FiltroExtracciones) ([]domain.Extraccion, error) {
			filtro = recibido
			return []domain.Extraccion{}, nil
		},
	}
	h := &Handler{
		Casos: casos, Auth: &auth.Autenticador{DevBypass: true}, MaxUpload: 10 << 20,
	}
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/extracciones?estado=fallido&desde=2026-12-01T00:00:00Z&hasta=2026-12-12T00:00:00Z&limite=7&desplazamiento=3",
		nil,
	)
	res := httptest.NewRecorder()
	h.Rutas().ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", res.Code, res.Body.String())
	}
	if filtro.Estado != "fallido" || filtro.Limite != 7 || filtro.Desplazamiento != 3 {
		t.Fatalf("filtro recibido = %+v", filtro)
	}
	if filtro.Desde == nil || filtro.Hasta == nil ||
		!filtro.Desde.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) ||
		!filtro.Hasta.Equal(time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("rango de fechas recibido = %+v", filtro)
	}
}

func TestRutasHumaCreaExtraccionMultipart(t *testing.T) {
	id := uuid.MustParse("9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d")
	fecha := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	var imagenRecibida []byte
	var nombreRecibido string
	casos := &casosHumaStub{
		crear: func(_ context.Context, _ domain.Actor, params service.ParamsCrear) (service.ResultadoCrear, error) {
			imagenRecibida = append([]byte(nil), params.Imagen...)
			nombreRecibido = params.NombreArchivo
			return service.ResultadoCrear{
				Extraccion: domain.Extraccion{
					ID: id, Estado: domain.EstadoCompletado, NombreArchivo: params.NombreArchivo,
					FechaCreacion: fecha,
				},
			}, nil
		},
	}
	h := &Handler{
		Casos: casos, Auth: &auth.Autenticador{DevBypass: true}, MaxUpload: 10 << 20,
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	partHeader := textproto.MIMEHeader{}
	partHeader.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{
		"name": "imagen", "filename": "factura.png",
	}))
	partHeader.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, "imagen-de-prueba"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/extracciones", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	res := httptest.NewRecorder()
	h.Rutas().ServeHTTP(res, req)

	if res.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", res.Code, res.Body.String())
	}
	if got := res.Header().Get("Location"); got != "/api/v1/extracciones/"+id.String() {
		t.Fatalf("Location = %q", got)
	}
	if nombreRecibido != "factura.png" || string(imagenRecibida) != "imagen-de-prueba" {
		t.Fatalf("archivo recibido = %q, %q", nombreRecibido, imagenRecibida)
	}
	if !strings.Contains(res.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("Content-Type = %q", res.Header().Get("Content-Type"))
	}
}
