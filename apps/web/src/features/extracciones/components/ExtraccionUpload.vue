<script setup>
import { ref } from 'vue'

defineProps({
  procesando: Boolean,
  deshabilitado: Boolean,
})

const emit = defineEmits(['enviar'])

const archivo = ref(null)
const documentoId = ref('')
const error = ref('')

let clave = ''

const tiposPermitidos = [ 'application/pdf',
  'image/png',
  'image/jpeg',
  'image/tiff',
  'image/webp']

function seleccionarArchivo(event) {
  archivo.value = event.target.files[0] || null
  error.value = ''
  clave = ''
}

function cambiarDocumento() {
  error.value = ''
  clave = ''
}

function enviar() {
  error.value = ''

  const id = documentoId.value.trim()

  if (!archivo.value && !id) {
    error.value = 'Debes seleccionar una imagen o ingresar un documento.'
    return
  }

  if (archivo.value) {
    if (!tiposPermitidos.includes(archivo.value.type)) {
      error.value = 'Formato no permitido.'
      return
    }

    if (archivo.value.size > 10 * 1024 * 1024) {
      error.value = 'El archivo supera los 10 MiB.'
      return
    }
  }

  if (id && !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id)) {
    error.value = 'El identificador del documento debe ser un UUID.'
    return
  }

  clave ||= crypto.randomUUID()

  emit('enviar', {
    archivo: archivo.value,
    documentoId: id,
    clave,
  })
}
</script>

<template>
  <section class="panel">
    <h2>Nueva extracción</h2>

    <form @submit.prevent="enviar">
      <label for="imagen">Seleccionar imagen</label>

      <input
        id="imagen"
        type="file"
        accept=".pdf,application/pdf,.png,image/png,.jpg,.jpeg,image/jpeg,.tiff,.tif,image/tiff,.webp,image/webp"
        :disabled="deshabilitado"
        @change="seleccionarArchivo"
      />

      <small>PNG, JPEG, TIFF o WEBP. Máximo 10 MiB.</small>

      <label for="documento"> Identificador de Bóveda (opcional) </label>

      <input
        id="documento"
        v-model="documentoId"
        type="text"
        placeholder="UUID del documento"
        :disabled="deshabilitado"
        @input="cambiarDocumento"
      />

      <p v-if="error" class="error" role="alert">
        {{ error }}
      </p>

      <button type="submit" :disabled="deshabilitado">
        {{ procesando ? 'Procesando...' : 'Procesar documento' }}
      </button>
    </form>
  </section>
</template>
