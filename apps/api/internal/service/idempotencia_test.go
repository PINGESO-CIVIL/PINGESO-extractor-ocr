//go:build !sinproteccion_idempotencia

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"extractor-ocr/internal/boveda"
	"extractor-ocr/internal/domain"
)

func TestReservarClaveSegunElEstadoDeLaReserva(t *testing.T) {
	existente := uuid.New()
	casos := map[string]struct {
		reserva    domain.Reserva
		errReserva error
		errObtener error
		tipo       domain.Tipo // vacío: sin error
		repetida   bool
	}{
		"nueva":                     {reserva: domain.Reserva{Resultado: domain.ReservaNueva}},
		"conflicto":                 {reserva: domain.Reserva{Resultado: domain.ReservaConflicto}, tipo: domain.TipoNoProcesable},
		"en proceso":                {reserva: domain.Reserva{Resultado: domain.ReservaEnProceso}, tipo: domain.TipoConflicto},
		"completada sin extracción": {reserva: domain.Reserva{Resultado: domain.ReservaCompletada}, tipo: domain.TipoConflicto},
		"completada":                {reserva: domain.Reserva{Resultado: domain.ReservaCompletada, ExtraccionID: &existente}, repetida: true},
		"completada, falla obtener": {reserva: domain.Reserva{Resultado: domain.ReservaCompletada, ExtraccionID: &existente}, errObtener: domain.Nuevo(domain.TipoInterno, "bd"), tipo: domain.TipoInterno},
		"falla la reserva":          {errReserva: domain.Nuevo(domain.TipoInterno, "bd"), tipo: domain.TipoInterno},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			a := &almacenFalso{
				reservar: func(domain.ClaveIdem, string) (domain.Reserva, error) { return c.reserva, c.errReserva },
				obtener: func(id uuid.UUID) (domain.Extraccion, error) {
					return domain.Extraccion{ID: id}, c.errObtener
				},
			}
			s := nuevoServicio(a, motorFalso{}, nil)

			clave, repetida, err := s.reservarClave(context.Background(), actorPrueba, "k", "hash")
			if c.tipo != "" {
				if got := tipoDe(t, err); got != c.tipo {
					t.Fatalf("tipo = %q, esperado %q", got, c.tipo)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.repetida != (repetida != nil) {
				t.Fatalf("repetida = %v, esperado %v", repetida != nil, c.repetida)
			}
			if !c.repetida && (clave == nil || clave.Actor != "ana" || clave.Clave != "k") {
				t.Fatalf("clave reservada = %+v", clave)
			}
		})
	}
}

func TestReservarClaveSinClaveNoHaceNada(t *testing.T) {
	a := &almacenFalso{reservar: func(domain.ClaveIdem, string) (domain.Reserva, error) {
		t.Fatal("no debe consultar el almacén sin Idempotency-Key")
		return domain.Reserva{}, nil
	}}
	s := nuevoServicio(a, motorFalso{}, nil)
	clave, repetida, err := s.reservarClave(context.Background(), actorPrueba, "", "hash")
	if clave != nil || repetida != nil || err != nil {
		t.Fatalf("esperaba todo nil, obtuvo %v %v %v", clave, repetida, err)
	}
}

func TestCrearDevuelveLaExtraccionOriginalEnUnaRepeticion(t *testing.T) {
	original := uuid.New()
	a := &almacenFalso{reservar: func(domain.ClaveIdem, string) (domain.Reserva, error) {
		return domain.Reserva{Resultado: domain.ReservaCompletada, ExtraccionID: &original}, nil
	}}
	s := nuevoServicio(a, motorFalso{}, nil)

	r, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{Imagen: pngValido(t), IdempotencyKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Repetida || r.Extraccion.ID != original {
		t.Fatalf("resultado = %+v", r)
	}
	if len(a.creadas) != 0 {
		t.Fatal("una repetición idempotente no debe crear otra extracción")
	}
}

func TestLiberarClaveToleraNilYErroresDelAlmacen(t *testing.T) {
	a := &almacenFalso{liberar: func(domain.ClaveIdem) error { return errors.New("bd caída") }}
	s := nuevoServicio(a, motorFalso{}, nil)

	s.liberarClave(nil)
	if len(a.liberadas) != 0 {
		t.Fatal("con clave nil no se debe llamar al almacén")
	}
	s.liberarClave(&domain.ClaveIdem{Actor: "ana", Clave: "k"})
	if len(a.liberadas) != 1 {
		t.Fatalf("liberadas = %d, esperado 1 (el error solo se registra)", len(a.liberadas))
	}
}

func TestCrearPorDocumentoLiberaLaClaveSiFallaAntesDeProcesar(t *testing.T) {
	doc := uuid.New()
	grande := make([]byte, 200)
	casos := map[string]struct {
		b    *bovedaFalsa
		a    *almacenFalso
		max  int64
		want domain.Tipo
	}{
		"descarga falla":     {&bovedaFalsa{errDescarga: domain.Nuevo(domain.TipoNoProcesable, "no existe")}, &almacenFalso{}, 1 << 20, domain.TipoNoProcesable},
		"documento enorme":   {&bovedaFalsa{doc: boveda.Documento{Contenido: grande}}, &almacenFalso{}, 100, domain.TipoTamanoExcedido},
		"documento corrupto": {&bovedaFalsa{doc: boveda.Documento{Contenido: []byte("no es imagen")}}, &almacenFalso{}, 1 << 20, domain.TipoFormatoNoSoportado},
		"falla al persistir": {&bovedaFalsa{doc: boveda.Documento{Contenido: pngValido(t)}}, &almacenFalso{
			crear: func(domain.NuevaExtraccion) (domain.Extraccion, error) {
				return domain.Extraccion{}, domain.Nuevo(domain.TipoInterno, "bd caída")
			}}, 1 << 20, domain.TipoInterno},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			s := nuevoServicio(c.a, motorFalso{}, c.b)
			s.MaxUpload = c.max
			_, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{DocumentoID: &doc, IdempotencyKey: "k-1"})
			if got := tipoDe(t, err); got != c.want {
				t.Fatalf("tipo = %q, esperado %q", got, c.want)
			}
			if len(c.a.liberadas) != 1 {
				t.Fatalf("la clave debía liberarse una vez, se liberó %d", len(c.a.liberadas))
			}
		})
	}
}

func TestCrearSiNoSePuedeCompletarLiberaLaClave(t *testing.T) {
	a := &almacenFalso{completar: func(uuid.UUID, domain.Resultado) (domain.Extraccion, error) {
		return domain.Extraccion{}, domain.Nuevo(domain.TipoInterno, "bd caída")
	}}
	s := nuevoServicio(a, motorFalso{res: domain.Resultado{Texto: "x"}}, nil)

	_, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{Imagen: pngValido(t), IdempotencyKey: "k-3"})
	if got := tipoDe(t, err); got != domain.TipoInterno {
		t.Fatalf("tipo = %q, esperado interno", got)
	}
	if len(a.liberadas) != 1 {
		t.Fatalf("la clave debía liberarse, se liberó %d veces", len(a.liberadas))
	}
}
