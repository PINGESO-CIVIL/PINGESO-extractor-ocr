-- name: RegistrarAuditoria :exec
INSERT INTO auditoria (entidad, entidad_id, accion, actor, request_id, detalle)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListarAuditoriaDeEntidad :many
SELECT * FROM auditoria
WHERE entidad = $1 AND entidad_id = $2
ORDER BY id;
