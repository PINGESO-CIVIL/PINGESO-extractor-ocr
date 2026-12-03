// Package app ensambla las capas (config → store → service → handler) y el middleware.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"extractor-ocr/internal/auth"
	"extractor-ocr/internal/boveda"
	"extractor-ocr/internal/config"
	"extractor-ocr/internal/handler"
	"extractor-ocr/internal/httpx"
	"extractor-ocr/internal/ocr"
	"extractor-ocr/internal/service"
	"extractor-ocr/internal/store"
)

// NombreServicio aparece en todos los logs.
const NombreServicio = "extractor-ocr"

// App es el servicio ensamblado.
type App struct {
	Handler  http.Handler
	Servicio *service.Servicio
	pool     *pgxpool.Pool
}

// Nueva construye la aplicación. No ejecuta migraciones (eso lo hace el contenedor migrate).
func Nueva(ctx context.Context, cfg config.Config, log *slog.Logger) (*App, error) {
	pc, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL inválida: %w", err)
	}
	pc.MaxConns = 10
	pc.MaxConnLifetime = 30 * time.Minute
	pc.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("no se pudo crear el pool de PostgreSQL: %w", err)
	}

	motor := &ocr.Tesseract{Bin: cfg.TesseractBin, Idiomas: cfg.OCRLangs, Timeout: cfg.OCRTimeout}
	if err := motor.Verificar(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("motor OCR no disponible: %w", err)
	}

	clienteHTTP := &http.Client{Timeout: cfg.HTTPClientTimeout}
	var bov boveda.Servicio = boveda.NoConfigurada{}
	if cfg.BovedaURL != "" {
		bov = boveda.NuevoCliente(cfg.BovedaURL, clienteHTTP, cfg.MaxUpload)
	}

	svc := &service.Servicio{
		Almacen: store.New(pool), Motor: motor, Boveda: bov, Log: log,
		MaxUpload: cfg.MaxUpload, Obsoleta: cfg.ObsoletaTras,
	}

	aut := &auth.Autenticador{Cookie: cfg.AuthCookieName, Origen: cfg.FrontendURL, DevBypass: cfg.AuthDevBypass}
	if cfg.AuthDevBypass {
		log.Warn("AUTH_DEV_BYPASS activo: autenticación deshabilitada (solo API_ENV=dev)")
	} else {
		jwks := auth.NuevoJWKS(cfg.AuthJWKSURL, clienteHTTP, nil)
		aut.Verificador = auth.NuevoParseador(jwks, auth.Opciones{Issuer: cfg.AuthIssuer, Audience: cfg.AuthAudience})
	}

	h := &handler.Handler{Casos: svc, Auth: aut, Log: log, MaxUpload: cfg.MaxUpload, Docs: cfg.Env == config.EntornoDev}
	var raiz http.Handler = h.Rutas()
	raiz = httpx.CORS(cfg.FrontendURL)(raiz)
	raiz = httpx.Recuperar(log)(raiz)
	raiz = httpx.Registrar(log)(raiz)
	raiz = httpx.AsignarRequestID(raiz)

	return &App{Handler: raiz, Servicio: svc, pool: pool}, nil
}

// Close libera el pool de conexiones.
func (a *App) Close() { a.pool.Close() }
