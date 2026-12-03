//go:build !sinproteccion_idempotencia

package service

import (
	"context"

	"extractor-ocr/internal/domain"
)

// reservarClave aplica la protección de Idempotency-Key. Sin clave, no hay protección que aplicar.
// Devuelve la referencia a la clave reservada o, si es una repetición, la extracción original.
func (s *Servicio) reservarClave(ctx context.Context, actor domain.Actor, clave, hash string) (*domain.ClaveIdem, *domain.Extraccion, error) {
	if clave == "" {
		return nil, nil, nil
	}
	ref := domain.ClaveIdem{Actor: actor.ID, Clave: clave}
	r, err := s.Almacen.ReservarClave(ctx, ref, hash)
	if err != nil {
		return nil, nil, err
	}
	switch r.Resultado {
	case domain.ReservaNueva:
		return &ref, nil, nil
	case domain.ReservaConflicto:
		return nil, nil, domain.Nuevo(domain.TipoNoProcesable, "La Idempotency-Key ya fue usada con una petición distinta.")
	case domain.ReservaCompletada:
		if r.ExtraccionID != nil {
			e, err := s.Almacen.ObtenerExtraccion(ctx, *r.ExtraccionID)
			if err != nil {
				return nil, nil, err
			}
			return nil, &e, nil
		}
	}
	return nil, nil, domain.Nuevo(domain.TipoConflicto, "Una petición con la misma Idempotency-Key aún se está procesando.")
}

// liberarClave permite reintentar tras un fallo que no dejó resultado válido.
func (s *Servicio) liberarClave(c *domain.ClaveIdem) {
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), tiempoCierre)
	defer cancel()
	if err := s.Almacen.LiberarClave(ctx, *c); err != nil {
		s.log().Error("no se pudo liberar la Idempotency-Key", "error", err.Error())
	}
}
