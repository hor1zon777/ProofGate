<script setup lang="ts">
import AdminSelect from './AdminSelect.vue'
import { Plus, ChevronUp, ChevronDown, Trash2, ListFilter } from '@lucide/vue'
import { canEdit, type Policy, type CustomRule } from './app'
defineProps<{ disabled: boolean }>()
const current = defineModel<Policy>({ required: true })
import ConditionGroup from './ConditionGroup.vue'
function add() {
  current.value.rules ??= []
  // Read back through Vue's proxy before pushing the first rule.
  const list = current.value.rules
  let i = list.length + 1
  while (list.some((v) => v.name === '自定义规则 ' + i)) i++
  list.push({
    name: '自定义规则 ' + i,
    enabled: true,
    observe: true,
    effect: 'boost',
    match: 'all',
    conditions: [{ signal: 'recent', op: 'gte', value: 2 }],
  })
}
function move(i: number, n: number) {
  const list = current.value.rules!
  list.splice(i + n, 0, list.splice(i, 1)[0])
}
function formatUTC(at?: number) {
  return at ? new Date(at * 1000).toISOString().slice(0, 16) : ''
}
function setDate(rule: CustomRule, key: 'starts' | 'expires', e: Event) {
  const v = (e.target as HTMLInputElement).value
  if (!v) delete rule[key]
  else rule[key] = Date.parse(v + 'Z') / 1000
}
</script>
<template>
  <section class="card pad stack">
    <div class="spread wrap">
      <div>
        <h2 class="row">
          <ListFilter />
          自定义规则
        </h2>
        <p class="small">
          从上到下依次匹配，第一条命中的执行规则生效。仅观察的规则只记命中，不能降低内置追加验证要求。
        </p>
      </div>
      <button
        class="btn"
        type="button"
        v-if="canEdit"
        :disabled="disabled || (current.rules?.length || 0) >= 16"
        @click="add"
      >
        <Plus />
        添加规则
      </button>
    </div>
    <p v-if="!current.rules?.length" class="info-block">未添加自定义规则，采用上方的分级响应。</p>
    <fieldset v-for="(rule, i) in current.rules" :key="i" :disabled="disabled" class="rule-box stack">
      <div class="spread wrap">
        <div class="row">
          <strong class="order">{{ i + 1 }}</strong>
          <input v-model.trim="rule.name" aria-label="规则名称" required maxlength="30" />
        </div>
        <div class="tools">
          <label class="check-line">
            <input v-model="rule.enabled" type="checkbox" />
            启用
          </label>
          <label class="check-line">
            <input v-model="rule.observe" type="checkbox" />
            仅观察
          </label>
          <button
            type="button"
            class="icon-btn"
            aria-label="提高优先级"
            :disabled="i === 0"
            @click="move(i, -1)"
          >
            <ChevronUp />
          </button>
          <button
            type="button"
            class="icon-btn"
            aria-label="降低优先级"
            :disabled="i === current.rules!.length - 1"
            @click="move(i, 1)"
          >
            <ChevronDown />
          </button>
          <button
            type="button"
            class="icon-btn danger"
            aria-label="删除规则"
            @click="current.rules!.splice(i, 1)"
          >
            <Trash2 />
          </button>
        </div>
      </div>
      <div class="tools">
        <AdminSelect v-model="rule.match" aria-label="条件组合">
          <option value="all">全部条件成立</option>
          <option value="any">任一条件成立</option>
        </AdminSelect>
        <span class="small muted">时执行</span>
        <AdminSelect v-model="rule.effect" aria-label="处置方式">
          <option value="boost">提高难度</option>
          <option value="step_up">追加身份验证</option>
          <option value="deny">拒绝请求</option>
        </AdminSelect>
      </div>
      <ConditionGroup :group="rule" :depth="1" />
      <details>
        <summary>
          生效时段与自动失效（UTC）{{
            rule.expires && rule.expires * 1000 <= Date.now() ? ' · 已失效' : ''
          }}
        </summary>
        <div class="form-grid">
          <label class="field">
            生效时间
            <input
              type="datetime-local"
              :value="formatUTC(rule.starts)"
              @change="setDate(rule, 'starts', $event)"
            />
          </label>
          <label class="field">
            失效时间
            <input
              type="datetime-local"
              :value="formatUTC(rule.expires)"
              @change="setDate(rule, 'expires', $event)"
            />
          </label>
          <label class="field">
            每日开始
            <input type="time" v-model="rule.from" />
          </label>
          <label class="field">
            每日结束
            <input type="time" v-model="rule.until" />
          </label>
        </div>
        <p class="small">留空不限制。每日时段支持跨午夜，包含开始时刻，不含结束时刻。</p>
      </details>
    </fieldset>
  </section>
</template>
<style scoped>
h2 {
  margin-bottom: 5px;
}
.rule-box {
  background: var(--canvas);
  border: 1px solid var(--line);
  padding: 17px;
  min-width: 0;
  margin: 0;
  border-radius: 10px;
  gap: 13px;
}
.order {
  border-radius: 8px;
  background: var(--active);
  color: var(--brand);
  padding: 5px 11px;
}
details {
  padding: 4px 14px;
  border: 1px solid var(--line);
  background: var(--surface);
  box-shadow: var(--shadow);
  border-radius: 12px;
  color: var(--dim);
  font-size: 13px;
}
details[open] {
  padding-bottom: 14px;
}
details .form-grid {
  border-top: 1px solid var(--line);
  padding-block: 14px;
  margin-top: 4px;
}
@media (max-width: 720px) {
  .rule-box {
    padding: 12px;
  }
}
</style>
