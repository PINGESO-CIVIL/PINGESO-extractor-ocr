-- +goose Up
-- Claves Idempotency-Key. La PK (actor, clave) hace atómica la reserva de la clave.
CREATE TABLE idempotencia (
    actor          text        NOT NULL,
    clave          text        NOT NULL,
    hash_peticion  char(64)    NOT NULL,
    estado         text        NOT NULL DEFAULT 'en_proceso' CHECK (estado IN ('en_proceso', 'completada')),
    extraccion_id  uuid        REFERENCES extracciones (id) ON DELETE CASCADE,
    fecha_creacion timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (actor, clave)
);

CREATE INDEX idempotencia_extraccion_idx ON idempotencia (extraccion_id);

-- +goose Down
DROP TABLE idempotencia;
