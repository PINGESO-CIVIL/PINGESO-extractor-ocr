# Reporte E2E Determinista — Extractor OCR (PT5)

| Paso | Operación | Estado HTTP | Resultado |
| :--- | :--- | :---: | :--- |
| 1 | `POST /api/v1/extracciones` (imagen directa) | 201 | estado=completado, archivo=factura.png, texto=si, bloques=si |
| 2 | `POST /api/v1/extracciones` (referencia PT7) | 201 | estado=completado, descargas_pt7=1, envios_pt7=1 |
| 3 | `POST /api/v1/extracciones` (replay idempotente) | 201 | replayed=true, mismo_id=true, envios_pt7=1 |
| 4 | `POST /api/v1/extracciones` (archivo no imagen) | 415 | problem_json=true |
| 5 | `POST /api/v1/extracciones` (rol consulta sin permiso) | 403 | problem_json=true |
| 6 | `GET /api/v1/extracciones` (ventana actual, completado) | 200 | cantidad=2 |
| 7 | `GET /api/v1/extracciones` (ventana futura) | 200 | cantidad=0 |
| 8 | `GET /api/v1/extracciones` (paginación limite=1, offset=1) | 200 | cantidad=1 |
| 9 | Auditoría en PostgreSQL real | ok | registros_auditoria_ok=true |
