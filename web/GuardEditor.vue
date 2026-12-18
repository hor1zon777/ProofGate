<script setup lang="ts">
import FormField from './FormField.vue'
import type { Policy } from './app'
const props = defineProps<{ rules: Policy; disabled: boolean }>()
function toggleGuard() {
  const p = props.rules
  if (p.guard) delete p.guard
  else p.guard = { minimum: 100, completionDrop: 10, timeoutRise: 5 }
}
</script>
<template>
  <section class="card pad stack">
    <h2>评分与灰度保护</h2>
    <p class="small">
      评分取 IP、会话和对象使用率的最高值，加上业务成本分及近 10 分钟的历史加减分。缺失信号按未知处理。满
      100 分时，灰度组内拒绝请求。
    </p>
    <label class="field">
      业务成本分（0–30）
      <input
        type="number"
        :disabled="disabled"
        min="0"
        max="30"
        :value="rules.cost"
        placeholder="未知"
        @input="
          rules.cost =
            ($event.target as HTMLInputElement).value === ''
              ? undefined
              : Number(($event.target as HTMLInputElement).value)
        "
      />
    </label>
    <label class="check-line">
      <input
        type="checkbox"
        :checked="!!rules.guard"
        :disabled="disabled || (!rules.guard && (rules.rollout < 1 || rules.rollout >= 100))"
        @change="toggleGuard"
      />
      灰度期间自动回滚
    </label>
    <p class="small">
      生效比例设为 1–99%
      时可启用。对比上一版同动作、同分组的结果，两版对应分母都达到样本下限且任一指标触发时，恢复上一版整站策略。阈值
      0 表示不检查该项。
    </p>
    <div v-if="rules.guard" class="form-grid">
      <FormField label="样本下限">
        <input
          type="number"
          min="5"
          max="10000"
          v-model.number="rules.guard.minimum"
          required
          :disabled="disabled"
        />
      </FormField>
      <FormField label="正常完成率下降（百分点）">
        <input
          type="number"
          min="0"
          max="100"
          v-model.number="rules.guard.completionDrop"
          required
          :disabled="disabled"
        />
      </FormField>
      <FormField label="超时率上升（百分点）">
        <input
          type="number"
          min="0"
          max="100"
          v-model.number="rules.guard.timeoutRise"
          required
          :disabled="disabled"
        />
      </FormField>
    </div>
  </section>
</template>
