package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"extractor-ocr/internal/api"
)

func TestE2EConcurrenciaIdempotencia(t *testing.T) {
	env := iniciarEntorno(t, opcionesEntorno{})
	factura := cargarFacturaPrueba(t)
	docID := uuid.New()
	otroDocID := uuid.New()
	env.Boveda.RegistrarDocumento(docID, factura)
	env.Boveda.RegistrarDocumento(otroDocID, factura)
	env.Boveda.ConfigurarEnvio(http.StatusOK, 350*time.Millisecond)

	tok := env.Claves.Token(t, "u-idem-e2e", "operador")
	const clave = "idem-concurrencia-001"
	const concurrencia = 3

	type resultado struct {
		status   int
		replayed string
		body     []byte
	}
	resultados := make([]resultado, concurrencia)

	inicio := make(chan struct{})
	var wg sync.WaitGroup
	for i := range concurrencia {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-inicio
			resp, body := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
				Token:          tok,
				IdempotencyKey: clave,
				DocumentoID:    docID.String(),
			})
			resultados[idx] = resultado{
				status:   resp.StatusCode,
				replayed: resp.Header.Get("Idempotent-Replayed"),
				body:     body,
			}
		}(i)
	}
	close(inicio)
	wg.Wait()

	creadasNuevas := 0
	rechazadasOConfirmadas := 0
	var idOriginal uuid.UUID
	for _, r := range resultados {
		switch {
		case r.status == http.StatusCreated && r.replayed == "":
			creadasNuevas++
			var e api.ExtraccionResponse
			if err := json.Unmarshal(r.body, &e); err != nil {
				t.Fatalf("decodificar extracción creada: %v", err)
			}
			idOriginal = e.ID
		case r.status == http.StatusConflict:
			rechazadasOConfirmadas++
		case r.status == http.StatusCreated && r.replayed == "true":
			rechazadasOConfirmadas++
		default:
			t.Fatalf("respuesta inesperada en concurrencia: status=%d replayed=%q body=%s", r.status, r.replayed, string(r.body))
		}
	}
	if creadasNuevas != 1 || rechazadasOConfirmadas != concurrencia-1 {
		t.Fatalf("se esperaba 1 creación nueva y %d conflictos/replays; obtenido creadas=%d otras=%d", concurrencia-1, creadasNuevas, rechazadasOConfirmadas)
	}

	// En PostgreSQL real y en Bóveda (PT7) debe existir exactamente 1 ejecución.
	var totalDB int
	if err := env.Pool.QueryRow(context.Background(), `SELECT count(*) FROM extracciones WHERE documento_id = $1`, docID).Scan(&totalDB); err != nil {
		t.Fatalf("contar extracciones: %v", err)
	}
	if totalDB != 1 {
		t.Fatalf("extracciones en PostgreSQL=%d, esperado 1", totalDB)
	}
	if env.Boveda.Envios() != 1 {
		t.Fatalf("envíos a Bóveda PT7=%d, esperado 1", env.Boveda.Envios())
	}

	// Reintento secuencial con la misma clave y mismo payload → 201 con Idempotent-Replayed: true.
	env.Boveda.ConfigurarEnvio(http.StatusOK, 0)
	respReplay, bodyReplay := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:          tok,
		IdempotencyKey: clave,
		DocumentoID:    docID.String(),
	})
	if respReplay.StatusCode != http.StatusCreated {
		t.Fatalf("replay status=%d, esperado 201 (body: %s)", respReplay.StatusCode, string(bodyReplay))
	}
	if got := respReplay.Header.Get("Idempotent-Replayed"); got != "true" {
		t.Fatalf("Idempotent-Replayed=%q, esperado true", got)
	}
	var repetida api.ExtraccionResponse
	if err := json.Unmarshal(bodyReplay, &repetida); err != nil {
		t.Fatalf("decodificar replay: %v", err)
	}
	if repetida.ID != idOriginal {
		t.Fatalf("replay devolvió ID=%s, esperado %s", repetida.ID, idOriginal)
	}
	if env.Boveda.Envios() != 1 {
		t.Fatalf("el replay no debe reenviar a PT7; envios=%d", env.Boveda.Envios())
	}

	// Reutilización de la misma Idempotency-Key con payload distinto → 422 RFC 9457.
	respConflicto, bodyConflicto := postMultipartExtraccion(t, env.HTTP, env.BaseURL, peticionExtraccion{
		Token:          tok,
		IdempotencyKey: clave,
		DocumentoID:    otroDocID.String(),
	})
	if respConflicto.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("clave reutilizada con otro payload status=%d, esperado 422 (body: %s)", respConflicto.StatusCode, string(bodyConflicto))
	}
	if ct := respConflicto.Header.Get("Content-Type"); !strings.HasPrefix(ct, api.ContentTypeProblem) {
		t.Fatalf("Content-Type=%q, esperado %q", ct, api.ContentTypeProblem)
	}
}
