-- name: ReservarClaveIdempotencia :execrows
INSERT INTO idempotencia (actor, clave, hash_peticion)
VALUES ($1, $2, $3)
ON CONFLICT (actor, clave) DO NOTHING;

-- name: ObtenerClaveIdempotencia :one
SELECT * FROM idempotencia WHERE actor = $1 AND clave = $2;

-- name: VincularClaveConExtraccion :exec
UPDATE idempotencia SET extraccion_id = $3 WHERE actor = $1 AND clave = $2;

-- name: CompletarClaveIdempotencia :exec
UPDATE idempotencia SET estado = 'completada' WHERE actor = $1 AND clave = $2;

-- name: LiberarClaveIdempotencia :exec
DELETE FROM idempotencia WHERE actor = $1 AND clave = $2 AND estado = 'en_proceso';

-- name: LiberarClavesDeExtracciones :exec
DELETE FROM idempotencia WHERE estado = 'en_proceso' AND extraccion_id = ANY($1::uuid[]);
