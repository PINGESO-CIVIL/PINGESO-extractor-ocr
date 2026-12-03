package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// NuevaExtraccion son los datos con los que nace una extracción (estado "procesando").
type NuevaExtraccion struct {
	DocumentoID   *uuid.UUID
	NombreArchivo string
	TipoMIME      string
	TamanoBytes   int64
	SHA256        string
	CreadoPor     string
}

// Auditoria describe un cambio de datos de negocio, quién (Actor), qué (Accion) y cuándo (lo fija la base de datos al insertar).
type Auditoria struct {
	Accion    string
	Actor     string
	RequestID string
	Detalle   map[string]any
}

// ClaveIdem identifica una Idempotency-Key reservada por un actor.
type ClaveIdem struct {
	Actor string
	Clave string
}

// ResultadoReserva indica qué ocurrió al reservar una Idempotency-Key.
type ResultadoReserva string

const (
	ReservaNueva      ResultadoReserva = "nueva"
	ReservaCompletada ResultadoReserva = "completada"
	ReservaEnProceso  ResultadoReserva = "en_proceso"
	ReservaConflicto  ResultadoReserva = "conflicto" // misma clave, petición distinta
)

// Reserva es el resultado de ReservarClave.
type Reserva struct {
	Resultado    ResultadoReserva
	ExtraccionID *uuid.UUID
}

// FiltroExtracciones acota el listado.
type FiltroExtracciones struct {
	Estado         string
	Desde          *time.Time
	Hasta          *time.Time
	Limite         int
	Desplazamiento int
}

// Almacen es el contrato de persistencia que consume el service. Lo implementa
// internal/store sobre PostgreSQL; el service nunca conoce SQL.
type Almacen interface {
	Ping(ctx context.Context) error
	ReservarClave(ctx context.Context, c ClaveIdem, hash string) (Reserva, error)
	LiberarClave(ctx context.Context, c ClaveIdem) error
	CrearExtraccion(ctx context.Context, n NuevaExtraccion, aud Auditoria, clave *ClaveIdem) (Extraccion, error)
	CompletarExtraccion(ctx context.Context, id uuid.UUID, r Resultado, aud Auditoria, clave *ClaveIdem) (Extraccion, error)
	FallarExtraccion(ctx context.Context, id uuid.UUID, motivo string, aud Auditoria, clave *ClaveIdem) error
	ObtenerExtraccion(ctx context.Context, id uuid.UUID) (Extraccion, error)
	ListarExtracciones(ctx context.Context, f FiltroExtracciones) ([]Extraccion, error)
	FallarObsoletas(ctx context.Context, antes time.Time, actor string) (int, error)
}
