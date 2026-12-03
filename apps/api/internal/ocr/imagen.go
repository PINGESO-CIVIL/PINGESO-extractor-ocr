// Package ocr valida imágenes y ejecuta el motor OCR (Tesseract).
package ocr

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/tiff" // registra el decodificador TIFF
	_ "golang.org/x/image/webp" // registra el decodificador WEBP

	"extractor-ocr/internal/domain"
)

// MaxPixeles limita el tamaño decodificado para evitar bombas de descompresión.
const MaxPixeles = 25_000_000

// Imagen es una imagen validada y normalizada a PNG para el motor OCR.
type Imagen struct {
	MIME  string
	Ancho int
	Alto  int
	PNG   []byte
}

// TipoMIME detecta el formato por firma (magic bytes), ignorando el Content-Type declarado.
// Devuelve "" si no es PNG, JPEG, TIFF ni WEBP.
func TipoMIME(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("II*\x00")), bytes.HasPrefix(b, []byte("MM\x00*")):
		return "image/tiff"
	case len(b) >= 12 && bytes.Equal(b[0:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "image/webp"
	}
	return ""
}

// Preparar valida la firma, la integridad y las dimensiones, y re-codifica a PNG.
//   - Vacía o corrupta: TipoNoProcesable (422).
//   - Formato distinto de PNG/JPEG/TIFF/WEBP: TipoFormatoNoSoportado (415).
func Preparar(b []byte) (Imagen, error) {
	if len(b) == 0 {
		return Imagen{}, domain.Nuevo(domain.TipoNoProcesable, "La imagen está vacía.")
	}
	mime := TipoMIME(b)
	if mime == "" {
		return Imagen{}, domain.Nuevo(domain.TipoFormatoNoSoportado, "Solo se aceptan imágenes PNG, JPEG, TIFF o WEBP.")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return Imagen{}, domain.Envolver(domain.TipoNoProcesable, "La imagen está corrupta o incompleta.", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > MaxPixeles {
		return Imagen{}, domain.Nuevo(domain.TipoNoProcesable, "Las dimensiones de la imagen exceden el máximo permitido (25 megapíxeles).")
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return Imagen{}, domain.Envolver(domain.TipoNoProcesable, "La imagen está corrupta o incompleta.", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return Imagen{}, domain.Envolver(domain.TipoNoProcesable, "No se pudo normalizar la imagen.", err)
	}
	return Imagen{MIME: mime, Ancho: cfg.Width, Alto: cfg.Height, PNG: buf.Bytes()}, nil
}

// asegura que el decodificador JPEG esté registrado aunque no se use jpeg.Encode.
var _ = jpeg.Decode
