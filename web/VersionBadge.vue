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
.version-badge.sidebar-version {
  align-self: center;
  margin-bottom: max(20px, env(safe-area-inset-bottom));
  padding: 0;
  border: 0;
  border-radius: 0;
  background: transparent;
  color: #000;
  font-size: 12px;
  font-weight: 500;
}
@media (prefers-color-scheme: dark) {
  .version-badge.sidebar-version {
    color: #fff;
  }
}
</style>
