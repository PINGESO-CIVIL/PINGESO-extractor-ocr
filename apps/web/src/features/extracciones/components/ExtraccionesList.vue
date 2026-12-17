<script setup>
import ExtraccionItem from './ExtraccionItem.vue'

defineProps({
  extracciones: {
    type: Array,
    default: () => [],
  },
  cargando: Boolean,
  deshabilitado: Boolean,
})

const emit = defineEmits(['seleccionar', 'actualizar'])
</script>

<template>
  <section class="panel">
    <h2>Historial de extracciones</h2>

    <button type="button" :disabled="deshabilitado" @click="emit('actualizar')">
      Actualizar historial
    </button>

    <p v-if="cargando">Cargando extracciones...</p>

    <p v-else-if="extracciones.length === 0">No hay extracciones registradas.</p>

    <div v-else class="lista">
      <ExtraccionItem
        v-for="extraccion in extracciones"
        :key="extraccion.id"
        :extraccion="extraccion"
        :deshabilitado="deshabilitado"
        @seleccionar="emit('seleccionar', $event)"
      />
    </div>
  </section>
</template>
