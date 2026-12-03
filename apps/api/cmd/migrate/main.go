// Comando migrate: aplica las migraciones goose de db/migrations antes de que arranque la API.
// La API nunca migra al arrancar; este contenedor corre primero (docker compose: service_completed_successfully).
package main

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"extractor-ocr/db"
)

func main() {
	if err := run(context.Background(), os.Getenv("DATABASE_URL")); err != nil {
		fmt.Fprintln(os.Stderr, "migración fallida:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, url string) error {
	if url == "" {
		return fmt.Errorf("DATABASE_URL es obligatoria")
	}
	conn, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer conn.Close()

	var ultimo error
	for i := 0; i < 15; i++ { // espera a que PostgreSQL acepte conexiones
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		ultimo = conn.PingContext(pctx)
		cancel()
		if ultimo == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if ultimo != nil {
		return fmt.Errorf("PostgreSQL no responde: %w", ultimo)
	}

	sub, err := fs.Sub(db.Migraciones, "migrations")
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, conn, sub)
	if err != nil {
		return err
	}
	res, err := p.Up(ctx)
	if err != nil {
		return err
	}
	for _, r := range res {
		fmt.Printf("aplicada %s (%s)\n", r.Source.Path, r.Duration)
	}
	fmt.Printf("migraciones al día (%d aplicadas)\n", len(res))
	return nil
}
