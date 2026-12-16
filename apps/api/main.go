// Comando extractor-ocr: API HTTP del microservicio Extractor OCR (PT5).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"extractor-ocr/internal/app"
	"extractor-ocr/internal/config"
)

// version se inyecta en el build: -ldflags "-X main.version=<sha>".
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(os.Getenv("API_PORT")))
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	code := run(ctx, os.Getenv)
	stop()
	os.Exit(code)
}

func nuevoLogger(nivel string) *slog.Logger {
	var lv slog.Level
	_ = lv.UnmarshalText([]byte(nivel))
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}

// run arranca el servicio y bloquea hasta que ctx se cancela o el servidor falla.
func run(ctx context.Context, getenv func(string) string) int {
	cfg, err := config.Load(getenv, version)
	if err != nil {
		// Los errores de configuración no contienen valores secretos, solo nombres de variables.
		fmt.Fprintf(os.Stderr, "configuración inválida:\n%v\n", err)
		return 2
	}
	log := nuevoLogger(cfg.LogLevel).With("servicio", app.NombreServicio, "version", cfg.Version)

	a, err := app.Nueva(ctx, cfg, log)
	if err != nil {
		log.Error("no se pudo iniciar el servicio", "error", err.Error())
		return 1
	}
	defer a.Close()

	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if n, err := a.Servicio.RecuperarObsoletas(rctx); err != nil {
		log.Warn("no se pudieron recuperar extracciones obsoletas", "error", err.Error())
	} else if n > 0 {
		log.Warn("extracciones interrumpidas marcadas como fallidas", "cantidad", n)
	}
	cancel()

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           a.Handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("servicio iniciado", "puerto", cfg.Port, "entorno", cfg.Env)

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("el servidor terminó", "error", err.Error())
			return 1
		}
	case <-ctx.Done():
		sctx, c := context.WithTimeout(context.Background(), 15*time.Second)
		defer c()
		if err := srv.Shutdown(sctx); err != nil {
			log.Error("cierre forzado", "error", err.Error())
			return 1
		}
	}
	return 0
}

// urlSalud es la dirección del /healthz local; sin puerto usa el 8080 por defecto.
func urlSalud(port string) string {
	if port == "" {
		port = "8080"
	}
	return "http://127.0.0.1:" + port + "/healthz"
}

func healthcheck(port string) int {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(urlSalud(port))
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
