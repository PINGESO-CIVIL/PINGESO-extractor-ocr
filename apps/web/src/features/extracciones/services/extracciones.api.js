/** @typedef {import('../../../api/generated/openapi').components['schemas']['ExtraccionResponse']} Extraccion */

const API_URL = '/api/v1/extracciones'

async function solicitar(url, opciones = {}) {
  const respuesta = await fetch(url, {
    credentials: 'same-origin',
    ...opciones,
  })

  const datos = await respuesta.json().catch(() => null)

  if (!respuesta.ok) {
    throw new Error(datos?.detail || datos?.title || `Error HTTP ${respuesta.status}`)
  }

  return datos
}

/** @returns {Promise<Extraccion[]>} */
export async function listarExtracciones() {
  return solicitar(API_URL)
}

/** @returns {Promise<Extraccion>} */
export async function obtenerExtraccion(id) {
  return solicitar(`${API_URL}/${encodeURIComponent(id)}`)
}

/** @returns {Promise<Extraccion>} */
export async function crearExtraccion({ archivo, documentoId, clave }) {
  const formulario = new FormData()

  if (archivo) {
    formulario.append('imagen', archivo)
  }

  if (documentoId) {
    formulario.append('documento_id', documentoId)
  }

  return solicitar(API_URL, {
    method: 'POST',
    headers: {
      'Idempotency-Key': clave,
    },
    body: formulario,
  })
}
