//go:build sinproteccion_idempotencia

package service

import (
	"context"

	"extractor-ocr/internal/domain"
)

// Variante SOLO para la evidencia del Hito 2: compilada con
// `-tags sinproteccion_idempotencia` quita la protección de Idempotency-Key para
// demostrar que el e2e falla sin ella (ver scripts/e2e-evidencia.sh).
// Nunca debe usarse en una imagen ni en CI de producción.

func (s *Servicio) reservarClave(context.Context, domain.Actor, string, string) (*domain.ClaveIdem, *domain.Extraccion, error) {
	return nil, nil, nil
}

func (s *Servicio) liberarClave(*domain.ClaveIdem) {}
