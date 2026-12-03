package api

// ContentTypeProblem es el tipo de contenido de los errores (RFC 9457).
const ContentTypeProblem = "application/problem+json"

// ErrorCampo describe un error de validación de un campo concreto.
type ErrorCampo struct {
	Campo   string `json:"campo" example:"estado"`
	Mensaje string `json:"mensaje" example:"debe ser procesando, completado o fallido"`
}

// Problem es el cuerpo de error RFC 9457. Nunca contiene trazas, SQL ni rutas internas.
type Problem struct {
	Type      string       `json:"type" example:"https://httpstatuses.io/400"`
	Title     string       `json:"title" example:"Solicitud inválida"`
	Status    int          `json:"status" example:"400"`
	Detail    string       `json:"detail,omitempty" example:"El archivo enviado no posee un formato de imagen compatible."`
	Instance  string       `json:"instance,omitempty" example:"/api/v1/extracciones"`
	RequestID string       `json:"request_id,omitempty" example:"7d0c1d52-3c8d-4f5e-9a55-0d5b9f6b6f0a"`
	Errores   []ErrorCampo `json:"errores,omitempty"`
}
