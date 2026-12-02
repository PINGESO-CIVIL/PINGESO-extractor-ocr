
<script setup>
import ExtraccionUpload from '../components/ExtraccionUpload.vue'
import ExtraccionesList from '../components/ExtraccionesList.vue'
</script>

<template>
  <main class="extracciones-view">
    <h1>Extractor OCR</h1>

    <ExtraccionUpload />

    <ExtraccionesList />
  </main>
</template>

<style scoped>
.extracciones-view {
  padding: 24px;
}
</style>
