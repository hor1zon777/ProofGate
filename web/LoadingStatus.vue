<script setup lang="ts">
import { LoaderCircle } from '@lucide/vue'
</script>

<template>
  <span class="row" role="status">
    <LoaderCircle class="spin" aria-hidden="true" />
    <slot><span v-if="!$attrs['aria-label']">正在加载</span></slot>
  </span>
</template>
