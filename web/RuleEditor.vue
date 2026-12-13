<script setup lang="ts">
import { Plus, ChevronUp, ChevronDown, Trash2, ListFilter } from '@lucide/vue'
import { canEdit, type Policy, type CustomRule } from './app'
defineProps<{ disabled: boolean }>()
const current = defineModel<Policy>({ required: true })
const options = {
  ip: 'IP 额度使用率 %',
  session: '会话额度使用率 %',
  subject: '对象额度使用率 %',
  score: '综合风险分',
  recent: '近 10 分钟异常次数',
  abuse: '近 10 分钟确认滥用次数',
}
function add() {
  const list = (current.value.rules ??= [])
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
function addCondition(rule: CustomRule) {
  rule.conditions.push({ signal: 'session', op: 'gte', value: 40 })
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
        <select v-model="rule.match" aria-label="条件组合">
          <option value="all">全部条件成立</option>
          <option value="any">任一条件成立</option>
        </select>
        <span class="small muted">时执行</span>
        <select v-model="rule.effect" aria-label="处置方式">
          <option value="boost">提高难度</option>
          <option value="step_up">追加身份验证</option>
          <option value="deny">拒绝请求</option>
        </select>
      </div>
      <div class="criteria" v-for="(c, n) in rule.conditions" :key="n">
        <select v-model="c.signal" aria-label="信号">
          <option v-for="(name, key) in options" :value="key" :key="key">{{ name }}</option>
        </select>
        <select v-model="c.op" aria-label="比较方式">
          <option value="gte">大于等于</option>
          <option value="lt">小于</option>
          <option value="eq">等于</option>
        </select>
        <input
          type="number"
          v-model.number="c.value"
          aria-label="条件阈值"
          required
          min="0"
          max="100000000"
        />
        <button
          type="button"
          class="icon-btn flat"
          :disabled="rule.conditions.length === 1"
          aria-label="删除条件"
          @click="rule.conditions.splice(n, 1)"
        >
          <Trash2 />
        </button>
      </div>
      <button
        type="button"
        class="link"
        :disabled="rule.conditions.length >= 6"
        @click="addCondition(rule)"
      >
        <Plus />
        增加条件
      </button>
    </fieldset>
  </section>
</template>
<style scoped>
h2 {
  margin-bottom: 5px;
}
.rule-box {
  background: #f8faff;
  border: 1px solid var(--line);
  padding: 17px;
  min-width: 0;
  margin: 0;
  border-radius: 10px;
  gap: 13px;
}
.criteria {
  display: grid;
  grid-template-columns: minmax(200px, 2fr) minmax(125px, 1fr) minmax(75px, 1fr) 36px;
  gap: 8px;
}
.order {
  border-radius: 8px;
  background: #e2ebff;
  color: var(--brand);
  padding: 5px 11px;
}
@media (max-width: 720px) {
  .criteria {
    grid-template-columns: 1fr 76px 36px;
  }
  .criteria select:first-child {
    grid-column: 1/-1;
  }
  .rule-box {
    padding: 12px;
  }
}
</style>
