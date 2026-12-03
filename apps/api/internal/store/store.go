// Package store implementa domain.Almacen sobre PostgreSQL usando el código
// generado por sqlc (internal/repository). Es la única capa que habla con la base.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/repository"
)

// Store implementa domain.Almacen.
type Store struct {
	pool *pgxpool.Pool
	q    *repository.Queries
}

var _ domain.Almacen = (*Store)(nil)

// New crea el store sobre un pool ya abierto.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, q: repository.New(pool)}
}

func interno(err error) error {
	return domain.Envolver(domain.TipoInterno, "Error al acceder a la base de datos.", err)
}

// Ping comprueba que PostgreSQL contesta (lo usa /readyz).
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *Store) tx(ctx context.Context, fn func(q *repository.Queries) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return interno(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		var de *domain.Error
		if errors.As(err, &de) {
			return err
		}
		return interno(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return interno(err)
	}
	return nil
}

func auditar(ctx context.Context, q *repository.Queries, id uuid.UUID, a domain.Auditoria) error {
	det, err := json.Marshal(a.Detalle)
	if err != nil {
		return err
	}
	var rid *string
	if a.RequestID != "" {
		rid = &a.RequestID
	}
	return q.RegistrarAuditoria(ctx, repository.RegistrarAuditoriaParams{
		Entidad: "extraccion", EntidadID: id, Accion: a.Accion, Actor: a.Actor, RequestID: rid, Detalle: det,
	})
}

// ReservarClave reserva atómicamente la Idempotency-Key (PK actor+clave).
func (s *Store) ReservarClave(ctx context.Context, c domain.ClaveIdem, hash string) (domain.Reserva, error) {
	n, err := s.q.ReservarClaveIdempotencia(ctx, repository.ReservarClaveIdempotenciaParams{Actor: c.Actor, Clave: c.Clave, HashPeticion: hash})
	if err != nil {
		return domain.Reserva{}, interno(err)
	}
	if n == 1 {
		return domain.Reserva{Resultado: domain.ReservaNueva}, nil
	}
	fila, err := s.q.ObtenerClaveIdempotencia(ctx, repository.ObtenerClaveIdempotenciaParams{Actor: c.Actor, Clave: c.Clave})
	if errors.Is(err, pgx.ErrNoRows) {
		// La clave fue liberada entre ambas consultas: el cliente puede reintentar.
		return domain.Reserva{Resultado: domain.ReservaEnProceso}, nil
	}
	if err != nil {
		return domain.Reserva{}, interno(err)
	}
	switch {
	case fila.HashPeticion != hash:
		return domain.Reserva{Resultado: domain.ReservaConflicto}, nil
	case fila.Estado == "completada":
		return domain.Reserva{Resultado: domain.ReservaCompletada, ExtraccionID: fila.ExtraccionID}, nil
	}
	return domain.Reserva{Resultado: domain.ReservaEnProceso}, nil
}

// LiberarClave elimina una clave que sigue "en_proceso" para permitir el reintento.
func (s *Store) LiberarClave(ctx context.Context, c domain.ClaveIdem) error {
	if err := s.q.LiberarClaveIdempotencia(ctx, repository.LiberarClaveIdempotenciaParams{Actor: c.Actor, Clave: c.Clave}); err != nil {
		return interno(err)
	}
	return nil
}

// CrearExtraccion inserta la extracción, su auditoría y (si hay clave) la vincula, todo en una transacción.
func (s *Store) CrearExtraccion(ctx context.Context, n domain.NuevaExtraccion, aud domain.Auditoria, clave *domain.ClaveIdem) (domain.Extraccion, error) {
	var out domain.Extraccion
	err := s.tx(ctx, func(q *repository.Queries) error {
		fila, err := q.CrearExtraccion(ctx, repository.CrearExtraccionParams{
			DocumentoID: n.DocumentoID, NombreArchivo: n.NombreArchivo, TipoMime: n.TipoMIME,
			TamanoBytes: n.TamanoBytes, Sha256: n.SHA256, CreadoPor: n.CreadoPor,
		})
		if err != nil {
			return err
		}
		if err := auditar(ctx, q, fila.ID, aud); err != nil {
			return err
		}
		if clave != nil {
			if err := q.VincularClaveConExtraccion(ctx, repository.VincularClaveConExtraccionParams{Actor: clave.Actor, Clave: clave.Clave, ExtraccionID: &fila.ID}); err != nil {
				return err
			}
		}
		out, err = aDominio(fila)
		return err
	})
	return out, err
}

// CompletarExtraccion guarda el resultado OCR, la auditoría y cierra la clave de idempotencia.
func (s *Store) CompletarExtraccion(ctx context.Context, id uuid.UUID, r domain.Resultado, aud domain.Auditoria, clave *domain.ClaveIdem) (domain.Extraccion, error) {
	var out domain.Extraccion
	err := s.tx(ctx, func(q *repository.Queries) error {
		bloques := r.Bloques
		if bloques == nil {
			bloques = []domain.Bloque{}
		}
		raw, err := json.Marshal(bloques)
		if err != nil {
			return err
		}
		conf := r.Confianza
		fila, err := q.CompletarExtraccion(ctx, repository.CompletarExtraccionParams{ID: id, TextoExtraido: r.Texto, ConfianzaPromedio: &conf, Bloques: raw})
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Nuevo(domain.TipoConflicto, "La extracción ya no está en procesamiento.")
		}
		if err != nil {
			return err
		}
		if err := auditar(ctx, q, id, aud); err != nil {
			return err
		}
		if clave != nil {
			if err := q.CompletarClaveIdempotencia(ctx, repository.CompletarClaveIdempotenciaParams{Actor: clave.Actor, Clave: clave.Clave}); err != nil {
				return err
			}
		}
		out, err = aDominio(fila)
		return err
	})
	return out, err
}

// FallarExtraccion marca la extracción como fallida, audita y libera la clave para reintentar.
func (s *Store) FallarExtraccion(ctx context.Context, id uuid.UUID, motivo string, aud domain.Auditoria, clave *domain.ClaveIdem) error {
	return s.tx(ctx, func(q *repository.Queries) error {
		if _, err := q.FallarExtraccion(ctx, repository.FallarExtraccionParams{ID: id, MotivoFallo: &motivo}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // ya estaba cerrada
			}
			return err
		}
		if err := auditar(ctx, q, id, aud); err != nil {
			return err
		}
		if clave != nil {
			return q.LiberarClaveIdempotencia(ctx, repository.LiberarClaveIdempotenciaParams{Actor: clave.Actor, Clave: clave.Clave})
		}
		return nil
	})
}

// ObtenerExtraccion devuelve una extracción o TipoNoEncontrado.
func (s *Store) ObtenerExtraccion(ctx context.Context, id uuid.UUID) (domain.Extraccion, error) {
	fila, err := s.q.ObtenerExtraccion(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Extraccion{}, domain.Nuevo(domain.TipoNoEncontrado, "No existe una extracción con ese identificador.")
	}
	if err != nil {
		return domain.Extraccion{}, interno(err)
	}
	return aDominio(fila)
}

// ListarExtracciones lista de la más reciente a la más antigua.
func (s *Store) ListarExtracciones(ctx context.Context, f domain.FiltroExtracciones) ([]domain.Extraccion, error) {
	p := repository.ListarExtraccionesParams{
		Desde: f.Desde, Hasta: f.Hasta,
		Limite: int32(f.Limite), Desplazamiento: int32(f.Desplazamiento),
	}
	if f.Estado != "" {
		p.Estado = &f.Estado
	}
	filas, err := s.q.ListarExtracciones(ctx, p)
	if err != nil {
		return nil, interno(err)
	}
	out := make([]domain.Extraccion, 0, len(filas))
	for _, fila := range filas {
		e, err := aDominio(fila)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// FallarObsoletas cierra como fallidas las extracciones que quedaron en "procesando"
// desde antes de `antes` (el proceso murió a medio camino) y libera sus claves.
func (s *Store) FallarObsoletas(ctx context.Context, antes time.Time, actor string) (int, error) {
	var n int
	err := s.tx(ctx, func(q *repository.Queries) error {
		ids, err := q.FallarExtraccionesObsoletas(ctx, antes)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := auditar(ctx, q, id, domain.Auditoria{Accion: "extraccion.fallar", Actor: actor, Detalle: map[string]any{"motivo": "interrumpida"}}); err != nil {
				return err
			}
		}
		if len(ids) > 0 {
			if err := q.LiberarClavesDeExtracciones(ctx, ids); err != nil {
				return err
			}
		}
		n = len(ids)
		return nil
	})
	return n, err
}

func aDominio(f repository.Extraccione) (domain.Extraccion, error) {
	bloques := []domain.Bloque{}
	if len(f.Bloques) > 0 {
		if err := json.Unmarshal(f.Bloques, &bloques); err != nil {
			return domain.Extraccion{}, interno(err)
		}
	}
	return domain.Extraccion{
		ID: f.ID, DocumentoID: f.DocumentoID, NombreArchivo: f.NombreArchivo, TipoMIME: f.TipoMime,
		TamanoBytes: f.TamanoBytes, SHA256: f.Sha256, Estado: domain.Estado(f.Estado),
		TextoExtraido: f.TextoExtraido, ConfianzaPromedio: f.ConfianzaPromedio, Bloques: bloques,
		MotivoFallo: f.MotivoFallo, CreadoPor: f.CreadoPor,
		FechaCreacion: f.FechaCreacion.UTC(), FechaActualizacion: f.FechaActualizacion.UTC(),
	}, nil
}
