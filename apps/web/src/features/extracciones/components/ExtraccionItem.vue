<script setup>
defineProps({
  extraccion: {
    type: Object,
    required: true,
  },
  deshabilitado: Boolean,
})

const emit = defineEmits(['seleccionar'])
</script>

<template>
  <article class="extraccion-item">
    <div>
      <strong>{{ extraccion.nombre_archivo }}</strong>

      <p>
        {{ new Date(extraccion.fecha_creacion).toLocaleString('es-CL') }}
      </p>

      <span class="estado" :class="extraccion.estado">
        {{ extraccion.estado }}
      </span>
    </div>

    <button type="button" :disabled="deshabilitado" @click="emit('seleccionar', extraccion.id)">
      Ver detalle
    </button>
  </article>
</template>
