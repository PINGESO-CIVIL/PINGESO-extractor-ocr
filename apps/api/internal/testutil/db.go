package testutil

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"extractor-ocr/db"
)

// BaseDatos crea una base de datos PostgreSQL aislada y migrada (con las migraciones reales de
// db/migrations) y devuelve su URL. Usa TEST_DATABASE_URL (conexión con permiso CREATEDB); si no
// está definida, la prueba se omite. La base se elimina al terminar.
func BaseDatos(t testing.TB) string {
	t.Helper()
	admin := os.Getenv("TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("TEST_DATABASE_URL no definida: se omite la prueba contra PostgreSQL real")
	}
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL inválida: %v", err)
	}
	conn, err := sql.Open("pgx", admin)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	nombre := fmt.Sprintf("test_%d_%d", time.Now().UnixNano(), os.Getpid())
	if _, err := conn.ExecContext(ctx, "CREATE DATABASE "+nombre); err != nil {
		t.Fatalf("no se pudo crear la base de pruebas: %v", err)
	}
	t.Cleanup(func() {
		c2, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(c2, "DROP DATABASE IF EXISTS "+nombre+" WITH (FORCE)")
		_ = conn.Close()
	})

	u.Path = "/" + nombre
	if err := migrar(ctx, u.String()); err != nil {
		t.Fatalf("migraciones: %v", err)
	}
	return u.String()
}

func migrar(ctx context.Context, urlDB string) error {
	conn, err := sql.Open("pgx", urlDB)
	if err != nil {
		return err
	}
	defer conn.Close()
	sub, err := fs.Sub(db.Migraciones, "migrations")
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, conn, sub)
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}
