package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/boveda"
	"extractor-ocr/internal/domain"
)

// almacenFalso es un domain.Almacen en memoria: cada método puede sobreescribirse y registra las llamadas.
type almacenFalso struct {
	mu sync.Mutex

	reservar    func(domain.ClaveIdem, string) (domain.Reserva, error)
	liberar     func(domain.ClaveIdem) error
	crear       func(domain.NuevaExtraccion) (domain.Extraccion, error)
	completar   func(uuid.UUID, domain.Resultado) (domain.Extraccion, error)
	fallar      func(uuid.UUID, string) error
	obtener     func(uuid.UUID) (domain.Extraccion, error)
	listar      func(domain.FiltroExtracciones) ([]domain.Extraccion, error)
	obsoletas   func(time.Time, string) (int, error)
	ping        func() error
	liberadas   []domain.ClaveIdem
	fallos      []string
	creadas     []domain.NuevaExtraccion
	completadas int
}

func (a *almacenFalso) Ping(context.Context) error {
	if a.ping != nil {
		return a.ping()
	}
	return nil
}

func (a *almacenFalso) ReservarClave(_ context.Context, c domain.ClaveIdem, hash string) (domain.Reserva, error) {
	if a.reservar != nil {
		return a.reservar(c, hash)
	}
	return domain.Reserva{Resultado: domain.ReservaNueva}, nil
}

func (a *almacenFalso) LiberarClave(_ context.Context, c domain.ClaveIdem) error {
	a.mu.Lock()
	a.liberadas = append(a.liberadas, c)
	a.mu.Unlock()
	if a.liberar != nil {
		return a.liberar(c)
	}
	return nil
}

func (a *almacenFalso) CrearExtraccion(_ context.Context, n domain.NuevaExtraccion, _ domain.Auditoria, _ *domain.ClaveIdem) (domain.Extraccion, error) {
	a.mu.Lock()
	a.creadas = append(a.creadas, n)
	a.mu.Unlock()
	if a.crear != nil {
		return a.crear(n)
	}
	return domain.Extraccion{ID: uuid.New(), NombreArchivo: n.NombreArchivo, Estado: domain.EstadoProcesando}, nil
}

func (a *almacenFalso) CompletarExtraccion(_ context.Context, id uuid.UUID, r domain.Resultado, _ domain.Auditoria, _ *domain.ClaveIdem) (domain.Extraccion, error) {
	a.mu.Lock()
	a.completadas++
	a.mu.Unlock()
	if a.completar != nil {
		return a.completar(id, r)
	}
	return domain.Extraccion{ID: id, Estado: domain.EstadoCompletado, TextoExtraido: r.Texto}, nil
}

func (a *almacenFalso) FallarExtraccion(_ context.Context, id uuid.UUID, motivo string, _ domain.Auditoria, _ *domain.ClaveIdem) error {
	a.mu.Lock()
	a.fallos = append(a.fallos, motivo)
	a.mu.Unlock()
	if a.fallar != nil {
		return a.fallar(id, motivo)
	}
	return nil
}

func (a *almacenFalso) ObtenerExtraccion(_ context.Context, id uuid.UUID) (domain.Extraccion, error) {
	if a.obtener != nil {
		return a.obtener(id)
	}
	return domain.Extraccion{ID: id}, nil
}

func (a *almacenFalso) ListarExtracciones(_ context.Context, f domain.FiltroExtracciones) ([]domain.Extraccion, error) {
	if a.listar != nil {
		return a.listar(f)
	}
	return nil, nil
}

func (a *almacenFalso) FallarObsoletas(_ context.Context, antes time.Time, actor string) (int, error) {
	if a.obsoletas != nil {
		return a.obsoletas(antes, actor)
	}
	return 0, nil
}

// motorFalso es un ocr.Motor que devuelve lo configurado.
type motorFalso struct {
	res domain.Resultado
	err error
}

func (m motorFalso) Extraer(context.Context, []byte) (domain.Resultado, error) { return m.res, m.err }
func (motorFalso) Verificar(context.Context) error                             { return nil }

// bovedaFalsa implementa boveda.Servicio.
type bovedaFalsa struct {
	doc         boveda.Documento
	errDescarga error
	errEnvio    error
	enviados    int
}

func (b *bovedaFalsa) Descargar(context.Context, domain.Actor, uuid.UUID) (boveda.Documento, error) {
	return b.doc, b.errDescarga
}

func (b *bovedaFalsa) EnviarResultado(context.Context, domain.Actor, uuid.UUID, string, domain.Extraccion) error {
	b.enviados++
	return b.errEnvio
}

// pngValido devuelve un PNG real de 8x8 píxeles.
func pngValido(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		img.SetGray(x, x, color.Gray{Y: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func nuevoServicio(a *almacenFalso, m motorFalso, b boveda.Servicio) *Servicio {
	if b == nil {
		b = boveda.NoConfigurada{}
	}
	return &Servicio{
		Almacen: a, Motor: m, Boveda: b,
		Log:       slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		MaxUpload: 1 << 20, Obsoleta: 5 * time.Minute,
	}
}

func tipoDe(t *testing.T, err error) domain.Tipo {
	t.Helper()
	if err == nil {
		t.Fatal("se esperaba un error")
	}
	return domain.TipoDe(err)
}
