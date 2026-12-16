package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/boveda"
	"extractor-ocr/internal/domain"
)

var actorPrueba = domain.Actor{ID: "ana", Token: "jwt", RequestID: "req-12345678"}

func TestCrearValidaLaSolicitud(t *testing.T) {
	doc := uuid.New()
	casos := map[string]struct {
		p    ParamsCrear
		max  int64
		want domain.Tipo
	}{
		"sin imagen ni documento":       {ParamsCrear{}, 1 << 20, domain.TipoInvalido},
		"documento sin Idempotency-Key": {ParamsCrear{DocumentoID: &doc}, 1 << 20, domain.TipoInvalido},
		"imagen demasiado grande":       {ParamsCrear{Imagen: []byte("0123456789")}, 5, domain.TipoTamanoExcedido},
		"formato no soportado":          {ParamsCrear{Imagen: []byte("esto no es una imagen")}, 1 << 20, domain.TipoFormatoNoSoportado},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			s := nuevoServicio(&almacenFalso{}, motorFalso{}, nil)
			s.MaxUpload = c.max
			_, err := s.Crear(context.Background(), actorPrueba, c.p)
			if got := tipoDe(t, err); got != c.want {
				t.Fatalf("tipo = %q, esperado %q", got, c.want)
			}
		})
	}
}

func TestCrearConImagenCompletaLaExtraccion(t *testing.T) {
	a := &almacenFalso{}
	m := motorFalso{res: domain.Resultado{Texto: "hola", Confianza: 0.8, Bloques: []domain.Bloque{{Linea: 1, Texto: "hola", Confianza: 0.8}}}}
	s := nuevoServicio(a, m, nil)

	r, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{Imagen: pngValido(t), NombreArchivo: `C:\docs\factura.png`})
	if err != nil {
		t.Fatal(err)
	}
	if r.Repetida || r.Extraccion.Estado != domain.EstadoCompletado || r.Extraccion.TextoExtraido != "hola" {
		t.Fatalf("resultado = %+v", r)
	}
	if len(a.creadas) != 1 || a.creadas[0].NombreArchivo != "factura.png" || a.creadas[0].TipoMIME != "image/png" || a.creadas[0].CreadoPor != "ana" {
		t.Fatalf("extracción persistida = %+v", a.creadas)
	}
}

func TestCrearPorDocumentoUsaLaBoveda(t *testing.T) {
	doc := uuid.New()
	img := pngValido(t)

	casos := map[string]struct {
		nombre string
		want   string
	}{
		"sin nombre usa el de la Bóveda": {"", "desde-boveda.png"},
		"nombre enviado tiene prioridad": {"mio.png", "mio.png"},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			a := &almacenFalso{}
			b := &bovedaFalsa{doc: boveda.Documento{Contenido: img, Nombre: "desde-boveda.png"}}
			s := nuevoServicio(a, motorFalso{res: domain.Resultado{Texto: "x"}}, b)

			_, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{DocumentoID: &doc, IdempotencyKey: "k-1", NombreArchivo: c.nombre})
			if err != nil {
				t.Fatal(err)
			}
			if a.creadas[0].NombreArchivo != c.want {
				t.Fatalf("nombre = %q, esperado %q", a.creadas[0].NombreArchivo, c.want)
			}
			if b.enviados != 1 {
				t.Fatalf("la Bóveda debía recibir el resultado una vez, recibió %d", b.enviados)
			}
		})
	}
}

func TestCrearRegistraElFalloDelMotorOCR(t *testing.T) {
	casos := map[string]struct {
		errMotor error
		motivo   string
		want     domain.Tipo
	}{
		"tiempo agotado": {domain.Nuevo(domain.TipoTiempoAgotado, "lento"), "tiempo de procesamiento OCR agotado", domain.TipoTiempoAgotado},
		"no procesable":  {domain.Nuevo(domain.TipoNoProcesable, "ilegible"), "el motor OCR no pudo procesar la imagen", domain.TipoNoProcesable},
		"error genérico": {errors.New("tesseract murió"), "error interno del motor OCR", domain.TipoInterno},
	}
	for nombre, c := range casos {
		t.Run(nombre, func(t *testing.T) {
			a := &almacenFalso{}
			s := nuevoServicio(a, motorFalso{err: c.errMotor}, nil)
			_, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{Imagen: pngValido(t)})
			if got := tipoDe(t, err); got != c.want {
				t.Fatalf("tipo = %q, esperado %q", got, c.want)
			}
			if len(a.fallos) != 1 || a.fallos[0] != c.motivo {
				t.Fatalf("motivo registrado = %v, esperado %q", a.fallos, c.motivo)
			}
			if a.completadas != 0 {
				t.Fatal("no debe completarse una extracción fallida")
			}
		})
	}
}

func TestCrearFallaSiLaBovedaNoConfirma(t *testing.T) {
	doc := uuid.New()
	a := &almacenFalso{}
	b := &bovedaFalsa{doc: boveda.Documento{Contenido: pngValido(t)}, errEnvio: domain.Nuevo(domain.TipoDependencia, "rechazó")}
	s := nuevoServicio(a, motorFalso{res: domain.Resultado{Texto: "x"}}, b)

	_, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{DocumentoID: &doc, IdempotencyKey: "k-2"})
	if got := tipoDe(t, err); got != domain.TipoDependencia {
		t.Fatalf("tipo = %q, esperado dependencia", got)
	}
	if len(a.fallos) != 1 || !strings.Contains(a.fallos[0], "Bóveda") {
		t.Fatalf("motivo registrado = %v", a.fallos)
	}
}

func TestFallarSobreviveAUnAlmacenCaidoYUsaElLoggerPorDefecto(t *testing.T) {
	a := &almacenFalso{fallar: func(uuid.UUID, string) error { return errors.New("bd caída") }}
	s := nuevoServicio(a, motorFalso{err: errors.New("boom")}, nil)
	s.Log = nil // usa slog.Default()

	_, err := s.Crear(context.Background(), actorPrueba, ParamsCrear{Imagen: pngValido(t)})
	if got := tipoDe(t, err); got != domain.TipoInterno {
		t.Fatalf("tipo = %q, esperado interno", got)
	}
	var de *domain.Error
	if !errors.As(err, &de) || de.Err == nil {
		t.Fatal("el error interno debe conservar la causa para los logs")
	}
}

func TestConsultasDelegan(t *testing.T) {
	id := uuid.New()
	ahora := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var antes time.Time
	var actor string
	a := &almacenFalso{
		obtener: func(i uuid.UUID) (domain.Extraccion, error) { return domain.Extraccion{ID: i}, nil },
		listar: func(f domain.FiltroExtracciones) ([]domain.Extraccion, error) {
			return []domain.Extraccion{{Estado: domain.Estado(f.Estado)}}, nil
		},
		obsoletas: func(t time.Time, a string) (int, error) { antes, actor = t, a; return 2, nil },
		ping:      func() error { return errors.New("sin bd") },
	}
	s := nuevoServicio(a, motorFalso{}, nil)
	s.Reloj = func() time.Time { return ahora }

	if e, err := s.Obtener(context.Background(), id); err != nil || e.ID != id {
		t.Fatalf("Obtener = %+v, %v", e, err)
	}
	if l, err := s.Listar(context.Background(), domain.FiltroExtracciones{Estado: "fallido"}); err != nil || len(l) != 1 || l[0].Estado != "fallido" {
		t.Fatalf("Listar = %+v, %v", l, err)
	}
	if err := s.Listo(context.Background()); err == nil {
		t.Fatal("Listo debe propagar el error del almacén")
	}
	n, err := s.RecuperarObsoletas(context.Background())
	if err != nil || n != 2 || actor != "sistema" || !antes.Equal(ahora.Add(-5*time.Minute)) {
		t.Fatalf("RecuperarObsoletas: n=%d err=%v antes=%v actor=%q", n, err, antes, actor)
	}
}

func TestAhoraUsaElRelojDelSistemaPorDefecto(t *testing.T) {
	s := &Servicio{}
	if d := time.Since(s.ahora()); d < 0 || d > time.Minute {
		t.Fatalf("ahora() se desvía %v del reloj del sistema", d)
	}
}

func TestNombreSeguro(t *testing.T) {
	largo := strings.Repeat("á", 300)
	casos := map[string]string{
		"factura.png":           "factura.png",
		`C:\Users\ana\foto.jpg`: "foto.jpg",
		"../../etc/passwd":      "passwd",
		"con\x00control\n.png":  "concontrol.png",
		"  espacios.png  ":      "espacios.png",
		"":                      "imagen",
		".":                     "imagen",
		"/":                     "imagen",
		largo:                   strings.Repeat("á", 255),
	}
	for entrada, want := range casos {
		if got := nombreSeguro(entrada); got != want {
			t.Errorf("nombreSeguro(%q) = %q, esperado %q", entrada, got, want)
		}
	}
}

func TestHuellaPeticionDistingueEntradas(t *testing.T) {
	doc := uuid.New()
	base := huellaPeticion([]byte("a"), nil, "n")
	if base != huellaPeticion([]byte("a"), nil, "n") {
		t.Fatal("la huella debe ser determinista")
	}
	otras := []string{
		huellaPeticion([]byte("b"), nil, "n"),
		huellaPeticion([]byte("a"), nil, "m"),
		huellaPeticion([]byte("a"), &doc, "n"),
		huellaPeticion(nil, &doc, "n"),
	}
	for i, o := range otras {
		if o == base {
			t.Errorf("la variante %d no debería coincidir con la base", i)
		}
	}
}
