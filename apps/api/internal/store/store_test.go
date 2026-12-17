package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"extractor-ocr/internal/domain"
	"extractor-ocr/internal/repository"
	"extractor-ocr/internal/testutil"
)

// La columna hash_peticion es char(64): los hashes de prueba usan la longitud real (SHA-256 en hex).
var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
)

func nuevoStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), testutil.BaseDatos(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return New(pool), pool
}

func nueva(actor string) domain.NuevaExtraccion {
	return domain.NuevaExtraccion{
		NombreArchivo: "factura.png", TipoMIME: "image/png", TamanoBytes: 10,
		SHA256: strings.Repeat("ab", 32), CreadoPor: actor,
	}
}

func aud(accion string) domain.Auditoria {
	return domain.Auditoria{Accion: accion, Actor: "ana", RequestID: "req-12345678", Detalle: map[string]any{"k": "v"}}
}

func tipoDe(t *testing.T, err error) domain.Tipo {
	t.Helper()
	if err == nil {
		t.Fatal("se esperaba un error")
	}
	return domain.TipoDe(err)
}

func TestCicloDeVidaConClaveDeIdempotencia(t *testing.T) {
	s, _ := nuevoStore(t)
	ctx := context.Background()
	clave := domain.ClaveIdem{Actor: "ana", Clave: "clave-1"}

	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	r, err := s.ReservarClave(ctx, clave, hashA)
	if err != nil || r.Resultado != domain.ReservaNueva {
		t.Fatalf("primera reserva = %+v, %v", r, err)
	}
	if r, _ = s.ReservarClave(ctx, clave, hashA); r.Resultado != domain.ReservaEnProceso {
		t.Fatalf("misma clave en curso = %+v", r)
	}
	if r, _ = s.ReservarClave(ctx, clave, hashB); r.Resultado != domain.ReservaConflicto {
		t.Fatalf("misma clave, otra petición = %+v", r)
	}

	creada, err := s.CrearExtraccion(ctx, nueva("ana"), aud("extraccion.crear"), &clave)
	if err != nil {
		t.Fatal(err)
	}
	if creada.Estado != domain.EstadoProcesando || creada.Bloques == nil {
		t.Fatalf("extracción creada = %+v", creada)
	}

	res := domain.Resultado{Texto: "hola", Confianza: 0.9, Bloques: []domain.Bloque{{Linea: 1, Texto: "hola", Confianza: 0.9}}}
	completa, err := s.CompletarExtraccion(ctx, creada.ID, res, aud("extraccion.completar"), &clave)
	if err != nil {
		t.Fatal(err)
	}
	if completa.Estado != domain.EstadoCompletado || completa.TextoExtraido != "hola" || len(completa.Bloques) != 1 {
		t.Fatalf("extracción completada = %+v", completa)
	}

	r, err = s.ReservarClave(ctx, clave, hashA)
	if err != nil || r.Resultado != domain.ReservaCompletada || r.ExtraccionID == nil || *r.ExtraccionID != creada.ID {
		t.Fatalf("reserva sobre clave completada = %+v, %v", r, err)
	}

	obtenida, err := s.ObtenerExtraccion(ctx, creada.ID)
	if err != nil || obtenida.ID != creada.ID {
		t.Fatalf("ObtenerExtraccion = %+v, %v", obtenida, err)
	}
}

func TestCompletarSinBloquesYSinClave(t *testing.T) {
	s, _ := nuevoStore(t)
	ctx := context.Background()
	creada, err := s.CrearExtraccion(ctx, nueva("ana"), aud("extraccion.crear"), nil)
	if err != nil {
		t.Fatal(err)
	}
	completa, err := s.CompletarExtraccion(ctx, creada.ID, domain.Resultado{Texto: "x", Confianza: 1}, aud("extraccion.completar"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if completa.Bloques == nil || len(completa.Bloques) != 0 {
		t.Fatalf("sin bloques debe guardarse una lista vacía, obtuvo %#v", completa.Bloques)
	}

	// Completar de nuevo: ya no está "procesando".
	_, err = s.CompletarExtraccion(ctx, creada.ID, domain.Resultado{}, aud("extraccion.completar"), nil)
	if got := tipoDe(t, err); got != domain.TipoConflicto {
		t.Fatalf("tipo = %q, esperado conflicto", got)
	}
}

func TestFallarLiberaLaClaveYEsIdempotente(t *testing.T) {
	s, _ := nuevoStore(t)
	ctx := context.Background()
	clave := domain.ClaveIdem{Actor: "ana", Clave: "clave-fallo"}
	if _, err := s.ReservarClave(ctx, clave, hashA); err != nil {
		t.Fatal(err)
	}
	creada, err := s.CrearExtraccion(ctx, nueva("ana"), aud("extraccion.crear"), &clave)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.FallarExtraccion(ctx, creada.ID, "el OCR falló", aud("extraccion.fallar"), &clave); err != nil {
		t.Fatal(err)
	}
	fallida, err := s.ObtenerExtraccion(ctx, creada.ID)
	if err != nil || fallida.Estado != domain.EstadoFallido || fallida.MotivoFallo == nil || *fallida.MotivoFallo != "el OCR falló" {
		t.Fatalf("extracción fallida = %+v, %v", fallida, err)
	}
	if r, _ := s.ReservarClave(ctx, clave, hashA); r.Resultado != domain.ReservaNueva {
		t.Fatalf("la clave debía quedar libre, resultado = %q", r.Resultado)
	}

	// Una extracción ya cerrada no vuelve a fallar ni genera error.
	if err := s.FallarExtraccion(ctx, creada.ID, "otra vez", aud("extraccion.fallar"), nil); err != nil {
		t.Fatalf("fallar una extracción ya cerrada debe ser un no-op: %v", err)
	}
	// Sin clave asociada.
	otra, err := s.CrearExtraccion(ctx, nueva("ana"), aud("extraccion.crear"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FallarExtraccion(ctx, otra.ID, "sin clave", aud("extraccion.fallar"), nil); err != nil {
		t.Fatal(err)
	}
}

func TestLiberarClave(t *testing.T) {
	s, _ := nuevoStore(t)
	ctx := context.Background()
	clave := domain.ClaveIdem{Actor: "ana", Clave: "liberable"}
	if _, err := s.ReservarClave(ctx, clave, hashA); err != nil {
		t.Fatal(err)
	}
	if err := s.LiberarClave(ctx, clave); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.ReservarClave(ctx, clave, hashA); r.Resultado != domain.ReservaNueva {
		t.Fatalf("resultado = %q, esperado nueva", r.Resultado)
	}
}

func TestObtenerInexistente(t *testing.T) {
	s, _ := nuevoStore(t)
	_, err := s.ObtenerExtraccion(context.Background(), uuid.New())
	if got := tipoDe(t, err); got != domain.TipoNoEncontrado {
		t.Fatalf("tipo = %q, esperado no_encontrado", got)
	}
}

func TestListarFiltraYPagina(t *testing.T) {
	s, _ := nuevoStore(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		e, err := s.CrearExtraccion(ctx, nueva("ana"), aud("extraccion.crear"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := s.FallarExtraccion(ctx, e.ID, "m", aud("extraccion.fallar"), nil); err != nil {
				t.Fatal(err)
			}
		}
	}

	todas, err := s.ListarExtracciones(ctx, domain.FiltroExtracciones{Limite: 10})
	if err != nil || len(todas) != 3 {
		t.Fatalf("listado completo = %d, %v", len(todas), err)
	}
	if !todas[0].FechaCreacion.After(todas[2].FechaCreacion) && !todas[0].FechaCreacion.Equal(todas[2].FechaCreacion) {
		t.Fatal("el listado debe ir de la más reciente a la más antigua")
	}
	fallidas, err := s.ListarExtracciones(ctx, domain.FiltroExtracciones{Estado: "fallido", Limite: 10})
	if err != nil || len(fallidas) != 1 {
		t.Fatalf("filtradas por estado = %d, %v", len(fallidas), err)
	}
	pagina, err := s.ListarExtracciones(ctx, domain.FiltroExtracciones{Limite: 1, Desplazamiento: 1})
	if err != nil || len(pagina) != 1 {
		t.Fatalf("paginado = %d, %v", len(pagina), err)
	}
	futuro := time.Now().Add(time.Hour)
	vacio, err := s.ListarExtracciones(ctx, domain.FiltroExtracciones{Desde: &futuro, Limite: 10})
	if err != nil || len(vacio) != 0 {
		t.Fatalf("desde en el futuro = %d, %v", len(vacio), err)
	}
	pasado := time.Now().Add(-time.Hour)
	rango, err := s.ListarExtracciones(ctx, domain.FiltroExtracciones{Desde: &pasado, Hasta: &futuro, Limite: 10})
	if err != nil || len(rango) != 3 {
		t.Fatalf("rango = %d, %v", len(rango), err)
	}
}

func TestFallarObsoletasCierraYLiberaClaves(t *testing.T) {
	s, _ := nuevoStore(t)
	ctx := context.Background()

	n, err := s.FallarObsoletas(ctx, time.Now().Add(time.Hour), "sistema")
	if err != nil || n != 0 {
		t.Fatalf("sin obsoletas: n = %d, err = %v", n, err)
	}

	clave := domain.ClaveIdem{Actor: "ana", Clave: "colgada"}
	if _, err := s.ReservarClave(ctx, clave, hashA); err != nil {
		t.Fatal(err)
	}
	creada, err := s.CrearExtraccion(ctx, nueva("ana"), aud("extraccion.crear"), &clave)
	if err != nil {
		t.Fatal(err)
	}

	n, err = s.FallarObsoletas(ctx, time.Now().Add(time.Hour), "sistema")
	if err != nil || n != 1 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	e, _ := s.ObtenerExtraccion(ctx, creada.ID)
	if e.Estado != domain.EstadoFallido {
		t.Fatalf("estado = %q, esperado fallido", e.Estado)
	}
	if r, _ := s.ReservarClave(ctx, clave, hashA); r.Resultado != domain.ReservaNueva {
		t.Fatalf("la clave debía liberarse, resultado = %q", r.Resultado)
	}
}

func TestAuditoriaNoSerializableSeReportaComoErrorInterno(t *testing.T) {
	s, _ := nuevoStore(t)
	mala := domain.Auditoria{Accion: "x", Actor: "ana", Detalle: map[string]any{"canal": make(chan int)}}
	_, err := s.CrearExtraccion(context.Background(), nueva("ana"), mala, nil)
	if got := tipoDe(t, err); got != domain.TipoInterno {
		t.Fatalf("tipo = %q, esperado interno", got)
	}
}

func TestRestriccionesDeLaBaseSeReportanComoErrorInterno(t *testing.T) {
	s, _ := nuevoStore(t)
	invalida := nueva("ana")
	invalida.NombreArchivo = "" // viola CHECK char_length >= 1
	_, err := s.CrearExtraccion(context.Background(), invalida, aud("extraccion.crear"), nil)
	if got := tipoDe(t, err); got != domain.TipoInterno {
		t.Fatalf("tipo = %q, esperado interno", got)
	}
}

func TestPoolCerradoDevuelveErroresInternos(t *testing.T) {
	s, pool := nuevoStore(t)
	pool.Close()
	ctx := context.Background()
	id := uuid.New()
	clave := domain.ClaveIdem{Actor: "ana", Clave: "k"}

	operaciones := map[string]func() error{
		"Ping":                func() error { return s.Ping(ctx) },
		"ReservarClave":       func() error { _, err := s.ReservarClave(ctx, clave, hashA); return err },
		"LiberarClave":        func() error { return s.LiberarClave(ctx, clave) },
		"CrearExtraccion":     func() error { _, err := s.CrearExtraccion(ctx, nueva("ana"), aud("x"), nil); return err },
		"CompletarExtraccion": func() error { _, err := s.CompletarExtraccion(ctx, id, domain.Resultado{}, aud("x"), nil); return err },
		"FallarExtraccion":    func() error { return s.FallarExtraccion(ctx, id, "m", aud("x"), nil) },
		"ObtenerExtraccion":   func() error { _, err := s.ObtenerExtraccion(ctx, id); return err },
		"ListarExtracciones":  func() error { _, err := s.ListarExtracciones(ctx, domain.FiltroExtracciones{Limite: 1}); return err },
		"FallarObsoletas":     func() error { _, err := s.FallarObsoletas(ctx, time.Now(), "sistema"); return err },
	}
	for nombre, op := range operaciones {
		t.Run(nombre, func(t *testing.T) {
			err := op()
			if err == nil {
				t.Fatal("se esperaba un error con el pool cerrado")
			}
			if nombre != "Ping" && domain.TipoDe(err) != domain.TipoInterno {
				t.Fatalf("tipo = %q, esperado interno", domain.TipoDe(err))
			}
		})
	}
}

func TestADominioConBloquesCorruptos(t *testing.T) {
	_, err := aDominio(repository.Extraccione{Bloques: []byte("{no es json")})
	if got := tipoDe(t, err); got != domain.TipoInterno {
		t.Fatalf("tipo = %q, esperado interno", got)
	}
	e, err := aDominio(repository.Extraccione{})
	if err != nil || e.Bloques == nil {
		t.Fatalf("sin bloques debe dar lista vacía: %+v, %v", e, err)
	}
}
