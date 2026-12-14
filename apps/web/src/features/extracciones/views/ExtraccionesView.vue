<script setup>
import { onMounted } from 'vue'

import ExtraccionUpload from '../components/ExtraccionUpload.vue'
import ExtraccionesList from '../components/ExtraccionesList.vue'
import ExtraccionDetalle from '../components/ExtraccionDetalle.vue'

import { useExtracciones } from '../composables/useExtracciones'

const {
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
} = useExtracciones()

onMounted(cargar)
</script>

<template>
  <section class="extracciones-view">
    <header>
      <h1>Extractor OCR</h1>
      <p>Procesamiento y reconocimiento de documentos</p>
    </header>

    <p v-if="error" class="error" role="alert">
      {{ error }}
    </p>

    <ExtraccionUpload :procesando="procesando" :deshabilitado="ocupado" @enviar="crear" />

    <ExtraccionesList
      :extracciones="extracciones"
      :cargando="cargando"
      :deshabilitado="ocupado"
      @seleccionar="seleccionar"
      @actualizar="cargar"
    />

    <p v-if="cargandoDetalle">Cargando detalle...</p>

    <ExtraccionDetalle
      v-if="seleccionada"
      :extraccion="seleccionada"
      :deshabilitado="ocupado"
      @cerrar="cerrarDetalle"
    />
  </section>
</template>
