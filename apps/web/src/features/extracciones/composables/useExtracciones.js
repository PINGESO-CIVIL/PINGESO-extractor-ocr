import { ref, computed } from 'vue'

import {
  listarExtracciones,
  obtenerExtraccion,
  crearExtraccion,
} from '../services/extracciones.api'

export function useExtracciones() {
  const extracciones = ref([])
  const seleccionada = ref(null)

  const cargando = ref(false)
  const procesando = ref(false)
  const cargandoDetalle = ref(false)
  const error = ref('')

  const ocupado = computed(() => cargando.value || procesando.value || cargandoDetalle.value)

  async function cargar() {
    cargando.value = true
    error.value = ''

    try {
      extracciones.value = await listarExtracciones()
    } catch (err) {
      error.value = err.message
    } finally {
      cargando.value = false
    }
  }

  async function crear(datos) {
    procesando.value = true
    error.value = ''

    try {
      seleccionada.value = await crearExtraccion(datos)
      await cargar()
    } catch (err) {
      error.value = err.message
    } finally {
      procesando.value = false
    }
  }

  async function seleccionar(id) {
    cargandoDetalle.value = true
    error.value = ''

    try {
      seleccionada.value = await obtenerExtraccion(id)
    } catch (err) {
      error.value = err.message
    } finally {
      cargandoDetalle.value = false
    }
  }

  function cerrarDetalle() {
    seleccionada.value = null
  }

  return {
    extracciones,
    seleccionada,
    cargando,
    procesando,
    cargandoDetalle,
    ocupado,
    error,
    cargar,
    crear,
    seleccionar,
    cerrarDetalle,
  }
}
