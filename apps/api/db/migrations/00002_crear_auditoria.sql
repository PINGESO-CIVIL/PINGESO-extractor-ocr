-- +goose Up
-- Auditoría de cambios de datos de negocio: quién (actor), qué (accion/entidad) y cuándo (fecha).
CREATE TABLE auditoria (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entidad     text        NOT NULL,
    entidad_id  uuid        NOT NULL,
    accion      text        NOT NULL,
    actor       text        NOT NULL,
    request_id  text,
    detalle     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    fecha       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX auditoria_entidad_idx ON auditoria (entidad, entidad_id, fecha);

-- +goose Down
DROP TABLE auditoria;
