-- +goose Up
-- Extracciones OCR. El servicio es dueño único de estos datos; la imagen original
-- vive en la Bóveda Documental (PT7) y aquí solo se guarda su huella (sha256).
CREATE TABLE extracciones (
    id                   uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    documento_id         uuid,
    nombre_archivo       text             NOT NULL CHECK (char_length(nombre_archivo) BETWEEN 1 AND 255),
    tipo_mime            text             NOT NULL,
    tamano_bytes         bigint           NOT NULL CHECK (tamano_bytes >= 0),
    sha256               char(64)         NOT NULL,
    estado               text             NOT NULL DEFAULT 'procesando'
                                          CHECK (estado IN ('procesando', 'completado', 'fallido')),
    texto_extraido       text             NOT NULL DEFAULT '',
    confianza_promedio   double precision CHECK (confianza_promedio BETWEEN 0 AND 1),
    bloques              jsonb            NOT NULL DEFAULT '[]'::jsonb,
    motivo_fallo         text,
    creado_por           text             NOT NULL,
    fecha_creacion       timestamptz      NOT NULL DEFAULT now(),
    fecha_actualizacion  timestamptz      NOT NULL DEFAULT now()
);

CREATE INDEX extracciones_fecha_idx ON extracciones (fecha_creacion DESC, id DESC);
CREATE INDEX extracciones_estado_idx ON extracciones (estado);
CREATE INDEX extracciones_documento_idx ON extracciones (documento_id) WHERE documento_id IS NOT NULL;

-- +goose Down
DROP TABLE extracciones;
