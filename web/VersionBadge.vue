<script setup lang="ts">
import { VERSION } from './version'
</script>

<template>
  <span class="version-badge" :title="'ProofGate 控制台版本 ' + VERSION">{{ VERSION }}</span>
</template>

<style scoped>
.version-badge {
  display: inline-flex;
  flex: none;
  padding: 3px 8px;
  border: 1px solid var(--blue-edge);
  border-radius: 6px;
  background: var(--active);
  color: var(--brand);
  font-family: ui-monospace, 'Cascadia Code', Consolas, monospace;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.25;
  letter-spacing: 0;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
</style>
