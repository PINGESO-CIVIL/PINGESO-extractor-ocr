-- name: CrearExtraccion :one
INSERT INTO extracciones (documento_id, nombre_archivo, tipo_mime, tamano_bytes, sha256, creado_por)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ObtenerExtraccion :one
SELECT * FROM extracciones WHERE id = $1;

-- name: ListarExtracciones :many
SELECT * FROM extracciones
WHERE (sqlc.narg('estado')::text IS NULL OR estado = sqlc.narg('estado')::text)
  AND (sqlc.narg('desde')::timestamptz IS NULL OR fecha_creacion >= sqlc.narg('desde')::timestamptz)
  AND (sqlc.narg('hasta')::timestamptz IS NULL OR fecha_creacion <= sqlc.narg('hasta')::timestamptz)
ORDER BY fecha_creacion DESC, id DESC
LIMIT sqlc.arg('limite')::int OFFSET sqlc.arg('desplazamiento')::int;

-- name: CompletarExtraccion :one
UPDATE extracciones
SET estado = 'completado',
    texto_extraido = $2,
    confianza_promedio = $3,
    bloques = $4,
    motivo_fallo = NULL,
    fecha_actualizacion = now()
WHERE id = $1 AND estado = 'procesando'
RETURNING *;

-- name: FallarExtraccion :one
UPDATE extracciones
SET estado = 'fallido',
    motivo_fallo = $2,
    fecha_actualizacion = now()
WHERE id = $1 AND estado = 'procesando'
RETURNING *;

-- name: FallarExtraccionesObsoletas :many
UPDATE extracciones
SET estado = 'fallido',
    motivo_fallo = 'interrumpida: el servicio se reinició antes de terminar el procesamiento',
    fecha_actualizacion = now()
WHERE estado = 'procesando' AND fecha_actualizacion < $1
RETURNING id;
