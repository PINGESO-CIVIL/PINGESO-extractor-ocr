// Package boveda es el adaptador de dominio sobre el cliente HTTP generado de la Bóveda Documental.
// Reenvía el JWT del usuario y el X-Request-Id, aplica timeout explícito y traduce errores HTTP a domain.
package boveda

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"

	"github.com/google/uuid"

	bovedaclient "extractor-ocr/internal/boveda/generated"
	"extractor-ocr/internal/domain"
)

// Servicio es lo que el service necesita de la Bóveda.
type Servicio interface {
	// Descargar obtiene el contenido binario de un documento por referencia.
	Descargar(ctx context.Context, actor domain.Actor, id uuid.UUID) (Documento, error)
	// EnviarResultado adjunta el resultado OCR al documento. claveIdem hace segura la repetición.
	EnviarResultado(ctx context.Context, actor domain.Actor, id uuid.UUID, claveIdem string, e domain.Extraccion) error
}

// Documento es el contenido descargado de la Bóveda.
type Documento struct {
	Contenido []byte
	Nombre    string
}

// Cliente implementa Servicio delegando las llamadas HTTP al cliente generado por oapi-codegen.
type Cliente struct {
	Base     string
	HTTP     *http.Client // debe tener Timeout explícito
	MaxBytes int64
	api      *bovedaclient.Client
}

var _ Servicio = (*Cliente)(nil)

// NuevoCliente crea el cliente; no sigue redirecciones para no reenviar el JWT a otro host.
func NuevoCliente(base string, c *http.Client, maxBytes int64) *Cliente {
	cc := *c
	cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base = strings.TrimRight(base, "/")
	api, _ := bovedaclient.NewClient(base, bovedaclient.WithHTTPClient(&cc))
	return &Cliente{Base: base, HTTP: &cc, MaxBytes: maxBytes, api: api}
}

func (c *Cliente) clienteAPI() (*bovedaclient.Client, error) {
	if c.api != nil {
		return c.api, nil
	}
	var opts []bovedaclient.ClientOption
	if c.HTTP != nil {
		opts = append(opts, bovedaclient.WithHTTPClient(c.HTTP))
	}
	return bovedaclient.NewClient(strings.TrimRight(c.Base, "/"), opts...)
}

func editorActor(actor domain.Actor) bovedaclient.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		if actor.Token != "" {
			req.Header.Set("Authorization", "Bearer "+actor.Token)
		}
		if actor.RequestID != "" {
			req.Header.Set("X-Request-Id", actor.RequestID)
		}
		return nil
	}
}

// NoConfigurada se usa cuando BOVEDA_URL no está definida (solo dev/test).
type NoConfigurada struct{}

func (NoConfigurada) Descargar(context.Context, domain.Actor, uuid.UUID) (Documento, error) {
	return Documento{}, errNoConfigurada()
}

func (NoConfigurada) EnviarResultado(context.Context, domain.Actor, uuid.UUID, string, domain.Extraccion) error {
	return errNoConfigurada()
}

func errNoConfigurada() error {
	return domain.Nuevo(domain.TipoDependenciaNoDisponib, "La integración con la Bóveda Documental no está configurada.")
}

// Descargar implementa Servicio: GET /api/v1/documentos/{id}/contenido.
func (c *Cliente) Descargar(ctx context.Context, actor domain.Actor, id uuid.UUID) (Documento, error) {
	api, err := c.clienteAPI()
	if err != nil {
		return Documento{}, domain.Envolver(domain.TipoInterno, "No se pudo inicializar el cliente de la Bóveda.", err)
	}
	resp, err := api.DescargarDocumento(ctx, id, editorActor(actor))
	if err != nil {
		return Documento{}, errTransporte(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			return Documento{}, domain.Nuevo(domain.TipoNoProcesable, "El documento_id no existe en la Bóveda Documental.")
		}
		return Documento{}, errEstado(resp.StatusCode)
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return Documento{}, domain.Nuevo(domain.TipoDependencia, "La Bóveda devolvió un tipo de contenido inesperado.")
	}

	lim := c.MaxBytes
	if lim <= 0 {
		lim = 10 << 20
	}
	maxJSON := int64(base64.StdEncoding.EncodedLen(int(lim))) + 1024
	if resp.ContentLength > maxJSON {
		return Documento{}, domain.Nuevo(domain.TipoTamanoExcedido, "El documento de la Bóveda excede el tamaño máximo permitido.")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSON+1))
	if err != nil {
		return Documento{}, errTransporte(err)
	}
	if int64(len(body)) > maxJSON {
		return Documento{}, domain.Nuevo(domain.TipoTamanoExcedido, "El documento de la Bóveda excede el tamaño máximo permitido.")
	}

	var encoded string
	if err := json.Unmarshal(body, &encoded); err != nil {
		return Documento{}, domain.Envolver(domain.TipoDependencia, "La Bóveda devolvió un contenido inválido.", err)
	}
	contenido, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Documento{}, domain.Envolver(domain.TipoDependencia, "La Bóveda devolvió un contenido inválido.", err)
	}
	if int64(len(contenido)) > lim {
		return Documento{}, domain.Nuevo(domain.TipoTamanoExcedido, "El documento de la Bóveda excede el tamaño máximo permitido.")
	}

	nombre := "documento-" + id.String()
	if _, p, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && p["filename"] != "" {
		nombre = p["filename"]
	}
	return Documento{Contenido: contenido, Nombre: nombre}, nil
}

// EnviarResultado implementa Servicio: POST /api/v1/documentos/{id}/extraccion.
func (c *Cliente) EnviarResultado(ctx context.Context, actor domain.Actor, id uuid.UUID, claveIdem string, e domain.Extraccion) error {
	api, err := c.clienteAPI()
	if err != nil {
		return domain.Envolver(domain.TipoInterno, "No se pudo inicializar el cliente de la Bóveda.", err)
	}
	payload := bovedaclient.AdjuntarResultadoExtraccionJSONRequestBody{
		ExtraccionId:  e.ID,
		TextoExtraido: e.TextoExtraido,
		Bloques:       make([]bovedaclient.BloqueOCR, 0, len(e.Bloques)),
	}
	if e.ConfianzaPromedio != nil {
		payload.ConfianzaPromedio = *e.ConfianzaPromedio
	}
	for _, b := range e.Bloques {
		payload.Bloques = append(payload.Bloques, bovedaclient.BloqueOCR{
			Linea:     b.Linea,
			Texto:     b.Texto,
			Confianza: b.Confianza,
		})
	}
	params := &bovedaclient.AdjuntarResultadoExtraccionParams{
		IdempotencyKey: claveIdem,
	}
	if actor.RequestID != "" {
		reqID := actor.RequestID
		params.XRequestId = &reqID
	}
	resp, err := api.AdjuntarResultadoExtraccion(ctx, id, params, payload, editorActor(actor))
	if err != nil {
		return errTransporte(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errEstado(resp.StatusCode)
	}
	return nil
}

func errTransporte(err error) error {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return domain.Envolver(domain.TipoDependenciaNoDisponib, "La Bóveda Documental no respondió dentro del tiempo límite.", err)
	}
	if errors.Is(err, context.Canceled) {
		return domain.Envolver(domain.TipoTiempoAgotado, "La petición fue cancelada.", err)
	}
	return domain.Envolver(domain.TipoDependenciaNoDisponib, "La Bóveda Documental no está disponible.", err)
}

func errEstado(code int) error {
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return domain.Nuevo(domain.TipoProhibido, "La Bóveda Documental rechazó la autorización del usuario sobre el documento.")
	}
	return domain.Nuevo(domain.TipoDependencia, "La Bóveda Documental respondió con un error inesperado.")
}
