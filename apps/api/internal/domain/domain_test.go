package domain

import (
	"errors"
	"fmt"
	"testing"
)

func TestEstadoValido(t *testing.T) {
	for _, e := range []Estado{EstadoProcesando, EstadoCompletado, EstadoFallido} {
		if !e.Valido() {
			t.Errorf("%q debería ser un estado válido", e)
		}
	}
	for _, e := range []Estado{"", "desconocido", "COMPLETADO"} {
		if e.Valido() {
			t.Errorf("%q no debería ser un estado válido", e)
		}
	}
}

func TestErrorMensajeYCausa(t *testing.T) {
	causa := errors.New("falla interna")
	sinCausa := Nuevo(TipoInvalido, "dato inválido")
	if got, want := sinCausa.Error(), "invalido: dato inválido"; got != want {
		t.Fatalf("Error() = %q, esperado %q", got, want)
	}
	if sinCausa.Unwrap() != nil {
		t.Fatal("un error sin causa no debe envolver nada")
	}

	conCausa := Envolver(TipoInterno, "no se pudo guardar", causa)
	if got, want := conCausa.Error(), "interno: no se pudo guardar: falla interna"; got != want {
		t.Fatalf("Error() = %q, esperado %q", got, want)
	}
	if !errors.Is(conCausa, causa) {
		t.Fatal("errors.Is debe encontrar la causa interna")
	}
}

func TestTipoDe(t *testing.T) {
	casos := map[string]struct {
		err  error
		want Tipo
	}{
		"error de dominio":         {Nuevo(TipoNoEncontrado, "x"), TipoNoEncontrado},
		"error de dominio anidado": {fmt.Errorf("contexto: %w", Nuevo(TipoConflicto, "x")), TipoConflicto},
		"error desconocido":        {errors.New("otro"), TipoInterno},
		"nil":                      {nil, TipoInterno},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			if got := TipoDe(c.err); got != c.want {
				t.Fatalf("TipoDe = %q, esperado %q", got, c.want)
			}
		})
	}
}
