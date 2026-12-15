<script setup lang="ts">
// "What happened": one plain sentence after the reader acts, built from the real result. Hidden while empty.
defineProps<{ text?: string }>()
</script>
<template><p v-if="text" class="wg-take" role="status" aria-live="polite"><b>What happened:</b> {{ text }}</p></template>
