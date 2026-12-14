<script setup>
defineProps({
  extraccion: {
    type: Object,
    required: true,
  },
  deshabilitado: Boolean,
})

const emit = defineEmits(['cerrar'])
</script>

<template>
  <section class="panel">
    <h2>Detalle de extracción</h2>

    <p>
      <strong>Archivo:</strong>
      {{ extraccion.nombre_archivo }}
    </p>

    <p>
      <strong>Identificador:</strong>
      {{ extraccion.id }}
    </p>

    <p>
      <strong>Estado:</strong>
      <span class="estado" :class="extraccion.estado">
        {{ extraccion.estado }}
      </span>
    </p>

    <p v-if="extraccion.confianza_promedio != null">
      <strong>Confianza promedio:</strong>
      {{ (extraccion.confianza_promedio * 100).toFixed(2) }}%
    </p>

    <p v-if="extraccion.motivo_fallo" class="error">
      {{ extraccion.motivo_fallo }}
    </p>

    <h3>Texto extraído</h3>

    <pre>{{ extraccion.texto_extraido || 'Sin texto reconocido.' }}</pre>

    <h3>Bloques reconocidos</h3>

    <p v-if="!extraccion.bloques?.length">No hay bloques disponibles.</p>

    <table v-else>
      <thead>
        <tr>
          <th>Línea</th>
          <th>Texto</th>
          <th>Confianza</th>
        </tr>
      </thead>

      <tbody>
        <tr v-for="(bloque, indice) in extraccion.bloques" :key="indice">
          <td>{{ bloque.linea }}</td>
          <td>{{ bloque.texto }}</td>
          <td>{{ (bloque.confianza * 100).toFixed(2) }}%</td>
        </tr>
      </tbody>
    </table>

    <button type="button" :disabled="deshabilitado" @click="emit('cerrar')">Cerrar detalle</button>
  </section>
</template>
