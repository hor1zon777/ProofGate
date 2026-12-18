<script setup lang="ts">
import AdminSelect from './AdminSelect.vue'
import { Plus, Trash2 } from '@lucide/vue'
import { type Group } from './app'
const props = defineProps<{ group: Group; depth: number }>()
const options = {
  cost: '业务成本分',
  frequency: '最高额度使用率 %',
  legitimate: '近 10 分钟确认正常次数',
  ip: 'IP 额度使用率 %',
  session: '会话额度使用率 %',
  subject: '对象额度使用率 %',
  score: '综合风险分',
  recent: '近 10 分钟异常次数',
  abuse: '近 10 分钟确认滥用次数',
}

function size() {
  return (props.group.conditions?.length || 0) + (props.group.groups?.length || 0)
}
function addGroup() {
  props.group.groups ??= []
  props.group.groups.push({ match: 'any', conditions: [{ signal: 'score', op: 'gte', value: 50 }] })
}
function addCondition() {
  props.group.conditions ??= []
  props.group.conditions.push({ signal: 'session', op: 'gte', value: 40 })
}
</script>
<template>
  <div class="criteria" v-for="(c, n) in group.conditions" :key="n">
    <AdminSelect v-model="c.signal" aria-label="信号">
      <option v-for="(name, key) in options" :value="key" :key="key">{{ name }}</option>
    </AdminSelect>
    <AdminSelect v-model="c.op" aria-label="比较方式">
      <option value="gte">大于等于</option>
      <option value="lt">小于</option>
      <option value="unknown">未知</option>
      <option value="eq">等于</option>
    </AdminSelect>
    <input
      v-if="c.op !== 'unknown'"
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
      :disabled="size() === 1"
      aria-label="删除条件"
      @click="group.conditions.splice(n, 1)"
    >
      <Trash2 />
    </button>
  </div>
  <button type="button" class="link" :disabled="size() >= 6" @click="addCondition">
    <Plus />
    增加条件
  </button>

  <button v-if="depth < 3" type="button" class="link" :disabled="size() >= 6" @click="addGroup">
    <Plus />
    增加条件组
  </button>
  <div class="nested stack" v-for="(child, i) in group.groups" :key="i">
    <div class="spread">
      <AdminSelect v-model="child.match" aria-label="子组组合">
        <option value="all">全部成立 AND</option>
        <option value="any">任一成立 OR</option>
      </AdminSelect>
      <button
        type="button"
        class="icon-btn"
        aria-label="删除条件组"
        :disabled="size() === 1"
        @click="group.groups!.splice(i, 1)"
      >
        <Trash2 />
      </button>
    </div>
    <ConditionGroup :group="child" :depth="depth + 1" />
  </div>
</template>
<style scoped>
.criteria {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr) minmax(75px, 1fr) 36px;
  gap: 8px;
}

.nested {
  border-left: 2px solid var(--blue-edge);
  padding-left: 12px;
  min-width: 0;
}
@media (max-width: 720px) {
  .criteria {
    grid-template-columns: minmax(0, 1fr) 76px 36px;
  }
  .criteria :deep(:is(select, .select-trigger):first-child) {
    grid-column: 1/-1;
  }
}
</style>
