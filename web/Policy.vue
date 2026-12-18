<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import FormField from './FormField.vue'
import SectionTabs from './SectionTabs.vue'
import {
  budgetDefaults,
  policySnapshot,
  draftPrefix,
  readDraft,
  clearDraft,
  mergeDraft,
  clone,
  type Draft,
} from './drafts'
import { APIError } from './app'
import { computed, ref, watch } from 'vue'
import { useBeforeUnload } from './pageChanges'
import { History, CircleHelp, ShieldCheck, Ban, Plus, Save, Undo2 } from '@lucide/vue'
import { api, app, canEdit, site, refreshSites, notify, errorText, warn, time, type Policy } from './app'
import OTP from './OTP.vue'
import Modal from './Modal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import RuleEditor from './RuleEditor.vue'
import Reviews from './Reviews.vue'
import Evaluation from './Evaluation.vue'
import GuardEditor from './GuardEditor.vue'
import Simulation from './Simulation.vue'
const mergeDialog = ref<InstanceType<typeof Modal>>()
const dialog = ref<InstanceType<typeof Modal>>()
const confirmation = ref<InstanceType<typeof ConfirmDialog>>()

function deferMerge() {
  window.location.hash = '#dashboard'
}
const otp = ref<InstanceType<typeof OTP>>()
const code = ref('')
type RecordItem = { actor: string; at: number; policy: string; version: number }
type BanItem = { id: string; kind: string; subject: string; note: string; until_at: number }
const selected = computed(() => site.value?.id || '')
const requestedSite = ref('')
const siteChoice = computed({
  get: () => requestedSite.value || selected.value,
  set: async (id: string) => {
    if (id === selected.value || requestedSite.value) return
    requestedSite.value = id
    if (await leave()) app.selected = id
    requestedSite.value = ''
  },
})
const groups: {
  title: string
  help: string
  fields: [
    keyof Pick<
      Policy,
      | 'work'
      | 'ttl'
      | 'cooldown'
      | 'perIp'
      | 'perSubject'
      | 'perMinute'
      | 'perSession'
      | 'boost'
      | 'stepUp'
      | 'rollout'
      | 'perDay'
    >,
    string,
    number,
    number,
    string,
  ][]
}[] = [
  {
    title: '计算与时效',
    help: '默认使用浏览器原生 PBKDF2。内存型算法需要 WebAssembly 支持，建议先在目标手机上试运行。',
    fields: [
      [
        'work',
        '计算量',
        100,
        2500,
        '加难时最多翻倍。v1 候选上限按算法分别除以 1、4、8，v2 再减半，向上取整。',
      ],
      ['ttl', '有效期（秒）', 30, 300, '挑战和票据分别计时。到期需要重新验证。'],
    ],
  },
  {
    title: '限流与配额',
    help: '各维度独立计数，任一硬性配额耗尽都会拒绝请求。',
    fields: [
      ['perIp', '每个 IP / 分钟', 1, 100000000, '同一动作下的来源 IP 限制'],
      ['perSession', '每个会话 / 分钟', 1, 100000000, '同一动作下的会话频率'],
      ['perSubject', '每个业务对象 / 分钟', 1, 100000000, '按匿名账号或接收号码标识计数'],
      ['cooldown', '冷却间隔（秒）', 0, 3600, '按对象计算，缺省时按会话。0 表示关闭。'],
      ['perMinute', '站点 / 分钟', 1, 100000000, '使用令牌桶，按时间补充额度'],
      ['perDay', '站点 / 天', 1, 100000000, '每天 UTC 00:00 重置'],
    ],
  },
  {
    title: '分级响应',
    help: '按请求频率和近期异常评估风险。已进入追加验证的请求不会签发挑战。',
    fields: [
      ['boost', '提高难度阈值', 1, 99, '达到阈值后提高计算量'],
      ['stepUp', '追加验证阈值', 2, 100, '高于加难阈值，由业务端核实身份'],
      [
        'rollout',
        '策略生效比例（%）',
        0,
        100,
        '按会话分组。0 仅记录命中，100 全量启用。硬性配额始终有效。',
      ],
    ],
  },
]
const versions = ref<RecordItem[]>([]),
  bans = ref<BanItem[]>([]),
  draft = ref<Policy>()
const scope = ref('')
const override = computed(() => !!scope.value && !!draft.value?.overrides?.[scope.value])
const rules = computed({
  get: () => (override.value ? draft.value!.overrides![scope.value] : draft.value!),
  set: (v) => {
    if (override.value) draft.value!.overrides![scope.value] = v
    else draft.value = v
  },
})
const disabled = computed(() => !canEdit.value || (!!scope.value && !override.value))
function budgetField(key: keyof typeof budgetDefaults) {
  return computed({
    get: () => rules.value[key] ?? budgetDefaults[key],
    set: (value: number) => (rules.value[key] = value),
  })
}
const mobileBudget = budgetField('mobileBudget')
const mobileDuty = budgetField('mobileDuty')
const desktopBudget = budgetField('desktopBudget')
const memoryKiB = budgetField('memoryKiB')
const template = ref('')
const templateNames: Record<string, string> = {
  login: '登录',
  register: '注册',
  sms: '短信',
  email: '邮件',
  download: '下载',
  comment: '评论',
  api: 'API',
}
function applyTemplate() {
  if (!scope.value || !template.value || !draft.value || !canEdit.value) return
  draft.value.overrides ??= {}
  draft.value.overrides[scope.value] = JSON.parse(JSON.stringify(app.templates[template.value]))
  template.value = ''
}
function toggleOverride() {
  if (!draft.value || !scope.value) return
  if (override.value) {
    delete draft.value.overrides![scope.value]
    if (!Object.keys(draft.value.overrides!).length) delete draft.value.overrides
  } else {
    const clone = JSON.parse(JSON.stringify(draft.value))
    delete clone.overrides
    draft.value.overrides ??= {}
    draft.value.overrides[scope.value] = clone
  }
}
const comparison = computed(() => {
  if (!site.value || !detail.value) return []
  const prev = JSON.parse(detail.value.policy) as Policy,
    cur = site.value.policy
  const rows: { key: string; before: string; after: string }[] = []
  const fields = groups.flatMap((g) => g.fields)
  for (const a of ['', ...site.value.actions]) {
    const x = a ? cur.overrides?.[a] : cur,
      y = a ? prev.overrides?.[a] : prev
    if (!x && !y) continue
    const title = (a || '默认') + ' · '
    for (const key of ['cost', 'guard'] as const) {
      if (JSON.stringify(x?.[key]) !== JSON.stringify(y?.[key]))
        rows.push({
          key: title + (key === 'cost' ? '成本分' : '自动回滚'),
          before: JSON.stringify(x?.[key] ?? '未设置'),
          after: JSON.stringify(y?.[key] ?? '未设置'),
        })
    }
    for (const k of [
      'algorithm',
      'algorithmVersion',
      'desktopBudget',
      'memoryKiB',
      'lowPower',
      'mobileBudget',
      'mobileDuty',
    ] as const) {
      if (x?.[k] !== y?.[k])
        rows.push({
          key:
            title +
            {
              algorithm: '算法',
              algorithmVersion: '算法版本',
              desktopBudget: '桌面预算',
              memoryKiB: '工作区上限',
              lowPower: '低功耗',
              mobileBudget: '移动预算',
              mobileDuty: '计算占比',
            }[k],
          before: String(x?.[k] ?? '默认'),
          after: String(y?.[k] ?? '默认'),
        })
    }
    for (const [k, name] of fields)
      if (x?.[k] !== y?.[k])
        rows.push({ key: title + name, before: String(x?.[k] ?? '继承'), after: String(y?.[k] ?? '继承') })
    if (JSON.stringify(x?.rules || []) !== JSON.stringify(y?.rules || []))
      rows.push({
        key: title + '规则',
        before: JSON.stringify(x?.rules || []),
        after: JSON.stringify(y?.rules || []),
      })
  }
  return rows
})
const tab = ref('rules'),
  modal = ref(''),
  pending = ref(false),
  error = ref(''),
  detail = ref<RecordItem>()
const emptyBlock = { kind: 'ip', value: '', minutes: 60, note: '' }
const block = ref({ ...emptyBlock })
const published = computed(() => site.value && policySnapshot(site.value.policy))
const changed = computed(() => !!draft.value && policySnapshot(draft.value) !== published.value)
let prefix = ''
const base = ref<Draft>(),
  saved = ref<Draft>(),
  choices = ref<Record<string, string>>({})
const savingError = ref(false)
const merged = computed(() =>
  saved.value && site.value ? mergeDraft(saved.value, site.value, choices.value) : undefined,
)
const incomplete = computed(() => merged.value?.changes.some((c) => c.conflict && !choices.value[c.field]))
let switching = false
function save() {
  if (!base.value || !draft.value || !canEdit.value || switching || saved.value) return
  try {
    if (changed.value)
      sessionStorage.setItem(
        prefix + base.value.version,
        JSON.stringify({ ...base.value, mine: draft.value }),
      )
    else clearDraft(prefix)
    savingError.value = false
  } catch {
    savingError.value = true
  }
}
useBeforeUnload(() => changed.value && !saved.value)
async function leave() {
  if (!changed.value || saved.value) return true
  save()
  if (!confirmation.value) return false
  const accepted = await confirmation.value.ask({
    title: '放弃修改？',
    message: savingError.value
      ? '当前标签页无法保存草稿。放弃后，未发布的策略修改将丢失。'
      : '“' + site.value?.name + '”的策略尚未发布。放弃修改将清除当前草稿，也可以保留草稿稍后继续编辑。',
    cancel: '继续编辑',
    action: savingError.value ? '放弃修改' : '保留草稿并继续',
    discard: savingError.value ? undefined : () => reset(),
    destructive: savingError.value,
  })
  if (accepted && savingError.value) reset()
  return accepted
}
defineExpose({ leave })
function reset(restore = false) {
  const s = site.value
  if (!s || !app.user) return
  switching = true
  prefix = draftPrefix(app.user.id, s.id)
  base.value = { version: s.version, base: clone(s.policy), mine: clone(s.policy) }
  draft.value = clone(s.policy)
  saved.value = undefined
  choices.value = {}
  try {
    if (restore && canEdit.value) {
      const item = readDraft(prefix)
      if (item && item.version === s.version && JSON.stringify(item.base) === JSON.stringify(s.policy)) {
        draft.value = item.mine
        notify('已恢复本标签页草稿')
      } else saved.value = item
    } else clearDraft(prefix)
    savingError.value = false
  } catch {
    savingError.value = true
  }
  switching = false
}
watch(draft, save, { deep: true, flush: 'sync' })
function mergeChanges() {
  if (!merged.value || incomplete.value) return
  const next = merged.value.policy
  reset()
  draft.value = next
  if (changed.value) open('publish')
}
const publishScope = computed(() => {
  if (!site.value || !draft.value || !['history', 'publish'].includes(modal.value)) return []
  const p = candidate()
  return site.value.actions.map((action) => {
    const v = p.overrides?.[action] ?? p
    return {
      action,
      rollout: v.rollout,
      algorithm: v.algorithm || 'pbkdf2',
      version: v.algorithmVersion || 1,
      work: v.work,
    }
  })
})
const loading = ref(false)
async function load() {
  const id = selected.value
  if (!id) return
  loading.value = true
  try {
    const [v, b] = await Promise.all([
      api<RecordItem[]>('sites/' + id + '/history'),
      api<BanItem[]>('bans?site=' + id),
    ])
    if (id === selected.value) {
      versions.value = v
      bans.value = b
    }
  } catch (e) {
    warn(e)
  } finally {
    if (id === selected.value) loading.value = false
  }
}
watch(
  selected,
  () => {
    scope.value = ''
    reset(true)
    void load()
  },
  { immediate: true },
)
type Estimate = {
  sample: number
  reviewed: number
  changed: number
  normal: number
  affected: number
  hard: number
  observed: Record<string, number>
  after: Record<string, number>
}
const estimate = ref<Estimate>()
let simulationID = 0
function candidate() {
  const p: Policy =
    modal.value === 'history' ? JSON.parse(detail.value!.policy) : JSON.parse(JSON.stringify(draft.value))
  if (p.overrides)
    for (const a of Object.keys(p.overrides)) if (!site.value?.actions.includes(a)) delete p.overrides[a]
  return p
}
function open(m: string) {
  if (modal.value === 'ban') block.value = { ...emptyBlock }
  code.value = ''
  error.value = ''
  modal.value = m
  const seq = ++simulationID
  estimate.value = undefined
  if (
    canEdit.value &&
    (m === 'publish' || (m === 'history' && detail.value?.version !== site.value?.version))
  ) {
    api<Estimate>('sites/' + site.value!.id + '/simulate', { days: 7, action: '', policy: candidate() })
      .then((v) => {
        if (seq === simulationID) estimate.value = v
      })
      .catch((e) => {
        if (seq === simulationID) error.value = errorText(e)
      })
  }
}
async function commit() {
  if (pending.value) return
  const s = site.value
  if (!s) return
  pending.value = true
  error.value = ''
  try {
    if (modal.value === 'ban') {
      await api('bans', { ...block.value, site: s.id })
      await dialog.value?.close()
      notify('封禁已生效')
    } else {
      if (!estimate.value || saved.value) return
      if (modal.value === 'history' && changed.value) {
        const accepted = await confirmation.value?.ask({
          title: '回滚到版本 v' + detail.value!.version + '？',
          message: '回滚后，当前未发布的策略草稿将被丢弃。已发布的历史版本仍可查看。',
          action: '放弃草稿并回滚',
          destructive: true,
        })
        if (!accepted) return
      }
      const policy = candidate()
      await api('sites/' + s.id, { ...s, policy, code: code.value })
      await otp.value?.showSuccess()
      await refreshSites()
      await dialog.value?.close()
      reset()
      notify('策略已发布')
    }
    await load()
  } catch (e) {
    otp.value?.showError(e)
    if (e instanceof APIError && e.code === 'stale' && !savingError.value) {
      save()
      try {
        await refreshSites()
        await dialog.value?.close()
        reset(true)
        await load()
        notify('线上策略已更新，请核对版本差异')
      } catch (err) {
        error.value = errorText(err)
      }
    } else error.value = errorText(e)
  } finally {
    pending.value = false
  }
}
async function remove(id: string) {
  try {
    await api('bans/' + id + '/remove', {})
    await load()
    notify('已解除封禁')
  } catch (e) {
    warn(e)
  }
}
function showHistory(record: RecordItem) {
  detail.value = record
  open('history')
}
</script>
<template>
  <ConfirmDialog ref="confirmation" />
  <div class="page-head">
    <div>
      <h1>风控策略</h1>
      <p>按站点设置计算成本、硬性配额和风险响应。</p>
    </div>
    <AdminSelect v-if="site" v-model="siteChoice" aria-label="选择站点">
      <option v-for="s in app.sites" :key="s.id" :value="s.id">{{ s.name }}</option>
    </AdminSelect>
  </div>
  <div v-if="!site" class="card empty">
    <ShieldCheck />
    <b>请先添加站点</b>
    <a href="#sites" class="btn primary">站点管理</a>
  </div>
  <div v-else class="stack">
    <div v-if="savingError" class="notice danger">无法保存草稿。刷新或关闭标签页将丢失修改，请先备份。</div>
    <Modal
      ref="mergeDialog"
      v-if="saved && merged"
      title="合并策略草稿"
      :form-state="choices"
      large
      @close="deferMerge"
    >
      <div class="stack">
        <p>
          草稿基于 v{{ saved.version }}，线上已更新到 v{{
            site.version
          }}。未冲突的修改自动合并，其他字段保留线上值。
        </p>
        <p v-if="merged.removed.length" class="notice warn">
          已删除的动作将忽略 · {{ merged.removed.join('、') }}
        </p>
        <div v-for="d in merged.changes" :key="d.field" class="info-block" style="overflow-wrap: anywhere">
          <b>{{ d.field }}</b>
          <p>原始 {{ JSON.stringify(d.before) ?? '未设置' }}</p>
          <p>线上 {{ JSON.stringify(d.live) ?? '未设置' }}</p>
          <p>草稿 {{ JSON.stringify(d.mine) ?? '未设置' }}</p>
          <AdminSelect v-if="d.conflict" :aria-label="d.field + ' 冲突处理'" v-model="choices[d.field]">
            <option disabled :value="undefined">选择保留版本</option>
            <option value="live">保留线上</option>
            <option value="mine">保留草稿</option>
          </AdminSelect>
        </div>
        <div class="form-actions">
          <button class="btn" @click="mergeDialog?.close(() => reset())">放弃旧草稿</button>
          <button class="btn primary" :disabled="incomplete" @click="mergeDialog?.close(mergeChanges)">
            合并并重新模拟
          </button>
        </div>
      </div>
    </Modal>
    <div class="spread wrap">
      <SectionTabs
        label="策略管理"
        v-model="tab"
        :before-change="tab === 'rules' ? leave : undefined"
        :items="{
          rules: '策略配置',
          bans: '封禁名单',
          review: '决策复核',
          evaluation: '发布评估',
          history: '版本历史',
        }"
      />
      <span class="pill" :class="site.active ? 'good' : ''">
        v{{ site.version }} · {{ site.active ? '运行中' : '已停用' }}
      </span>
    </div>
    <form class="stack" v-if="tab === 'rules' && rules" @submit.prevent="open('publish')">
      <section class="card pad spread wrap">
        <label class="field">
          策略范围
          <AdminSelect v-model="scope" aria-label="策略范围">
            <option value="">站点默认</option>
            <option v-for="a in site.actions" :value="a" :key="a">
              {{ a }} · {{ draft?.overrides?.[a] ? '独立' : '继承' }}
            </option>
          </AdminSelect>
        </label>
        <p class="small">
          {{
            scope
              ? override
                ? '使用独立参数，仍受站点总配额限制。'
                : '当前动作继承默认参数。'
              : '默认策略应用于没有独立配置的动作。'
          }}
        </p>
        <button type="button" class="btn" v-if="scope && canEdit" @click="toggleOverride">
          {{ override ? '恢复继承' : '设置独立策略' }}
        </button>
      </section>
      <section class="card pad stack" v-if="scope && canEdit">
        <div class="spread wrap">
          <h2>业务模板</h2>
          <div class="tools">
            <AdminSelect aria-label="业务模板" v-model="template">
              <option value="">选择模板</option>
              <option v-for="(name, key) in templateNames" :key="key" :value="key">{{ name }}</option>
            </AdminSelect>
            <button class="btn" type="button" :disabled="!template" @click="applyTemplate">
              应用到当前动作
            </button>
          </div>
        </div>
        <p class="small">
          替换当前动作的草稿参数与规则，可继续修改。站点总配额保持不变。短信发送前仍须在业务端预留费用。
        </p>
      </section>
      <div v-if="!canEdit" class="notice">当前账户只能查看此站点的策略。</div>
      <section class="card pad" v-for="group in groups" :key="group.title">
        <div class="group">
          <div>
            <h2>{{ group.title }}</h2>
            <p>{{ group.help }}</p>
          </div>
          <div class="form-grid">
            <label v-if="group === groups[0]" class="field">
              计算算法
              <AdminSelect
                :model-value="rules.algorithm || 'pbkdf2'"
                :disabled="disabled"
                aria-label="计算算法"
                @change="
                  rules.algorithm = ($event.target as HTMLSelectElement).value as Policy['algorithm']
                "
              >
                <option value="pbkdf2">PBKDF2 / SHA-256</option>
                <option value="argon2id">Argon2id · WASM</option>
                <option value="scrypt">Scrypt · WASM</option>
              </AdminSelect>
              <small>
                {{
                  rules.algorithm === 'argon2id'
                    ? '2 MiB，' + (rules.algorithmVersion || 1) + ' 轮，单线程'
                    : rules.algorithm === 'scrypt'
                      ? 'N=' + 1024 * (rules.algorithmVersion || 1) + '，r=8，p=1'
                      : '每次候选计算迭代 ' + 2500 * (rules.algorithmVersion || 1) + ' 次'
                }}
              </small>
            </label>
            <label class="field" v-if="group === groups[0]">
              算法版本
              <AdminSelect
                aria-label="算法版本"
                :model-value="rules.algorithmVersion || 1"
                @change="rules.algorithmVersion = Number(($event.target as HTMLSelectElement).value)"
                :disabled="disabled"
              >
                <option value="1">v1 · 兼容档</option>
                <option value="2">v2 · 单次计算量翻倍</option>
              </AdminSelect>
              <small>v2 同时减少候选数量。算法对整个动作生效，建议先在测试站点评估。</small>
            </label>
            <FormField
              v-for="[k, label, min, max, hint] in group.fields"
              :key="k"
              :label="scope && override ? label.replace('站点', '动作') : label"
            >
              <input
                type="number"
                :min="min"
                :max="max"
                :disabled="disabled"
                required
                v-model.number="rules[k]"
              />
              <small>{{ hint }}</small>
            </FormField>
            <template v-if="group === groups[0]">
              <FormField label="移动端时限（毫秒）">
                <input
                  type="number"
                  :disabled="disabled"
                  v-model.number="mobileBudget"
                  min="1000"
                  max="5000"
                  required
                />
                <small>仅累计派生计算耗时，排除调度等待和暂停。</small>
              </FormField>
              <FormField label="移动端计算占比（%）">
                <input
                  type="number"
                  :disabled="disabled"
                  v-model.number="mobileDuty"
                  min="30"
                  max="100"
                  required
                />
                <small>单线程调度目标，30% 至 100%。</small>
              </FormField>
              <FormField label="桌面时限（毫秒）">
                <input
                  type="number"
                  :disabled="disabled"
                  v-model.number="desktopBudget"
                  min="1000"
                  max="5000"
                  required
                />
                <small>计算超时后停止，不自动降低难度。</small>
              </FormField>
              <FormField label="算法工作区上限（KiB）">
                <input
                  type="number"
                  :disabled="disabled"
                  v-model.number="memoryKiB"
                  min="1024"
                  max="2048"
                  required
                />
                <small>Argon2id 和 Scrypt v2 需要 2048 KiB。WASM 总线性内存上限 4 MiB。</small>
              </FormField>
              <label class="check-line">
                <input v-model="rules.lowPower" type="checkbox" :disabled="disabled" />
                移动端低功耗模式
              </label>
              <p class="small">开启后计算占比最多 40%，增加让出次数，可能延长等待。</p>
            </template>
          </div>
        </div>
      </section>
      <GuardEditor :rules="rules" :disabled="disabled" />
      <RuleEditor v-model="rules" :disabled="disabled" />
      <div class="spread wrap save-row" v-if="canEdit">
        <span class="muted small">
          {{ changed ? '草稿未发布' : '当前策略已保存' }} · v{{ site.version }}
        </span>
        <div class="tools">
          <button class="btn" type="button" :disabled="!changed" @click="reset()">
            <Undo2 />
            撤销修改
          </button>
          <button class="btn" type="button" @click="open('simulate')">历史模拟</button>
          <button class="btn primary" :disabled="!changed">
            <Save />
            发布策略
          </button>
        </div>
      </div>
    </form>
    <Evaluation v-if="tab === 'evaluation'" :site="site" :key="site.id + site.version" />
    <Reviews v-if="tab === 'review'" :site="site" :key="site.id" />
    <Simulation
      v-if="modal === 'simulate' && draft"
      :site="site"
      :scope="scope"
      :draft="draft"
      @close="open('')"
    />
    <section class="card" v-if="tab === 'bans'" :aria-busy="loading">
      <div class="card-head">
        <h2>生效中的封禁</h2>
        <button v-if="canEdit" class="btn primary" @click="open('ban')">
          <Plus />
          添加封禁
        </button>
      </div>
      <LoadingStatus v-if="loading" class="empty">正在读取封禁名单</LoadingStatus>
      <div class="empty" v-else-if="!bans.length">
        <Ban />
        暂无封禁记录
      </div>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>类型</th>
              <th>标识摘要</th>
              <th>过期时间</th>
              <th>备注</th>
              <th v-if="canEdit">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="b in bans" :key="b.id">
              <td>{{ b.kind }}</td>
              <td>
                <code>{{ b.subject }}…</code>
              </td>
              <td>{{ time(b.until_at) }}</td>
              <td>{{ b.note || '—' }}</td>
              <td v-if="canEdit"><button class="link" @click="remove(b.id)">解除封禁</button></td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
    <section class="card" v-if="tab === 'history'" :aria-busy="loading">
      <div class="card-head">
        <h2 class="row">
          <History />
          策略版本
        </h2>
        <span class="small muted">最近 100 个版本</span>
      </div>
      <LoadingStatus v-if="loading" class="empty">正在读取版本历史</LoadingStatus>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>版本</th>
              <th>操作人</th>
              <th>发布时间</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="v in versions" :key="v.version">
              <td>
                <b>v{{ v.version }}</b>
                <small v-if="v.version === site.version">当前</small>
              </td>
              <td>{{ v.actor }}</td>
              <td>{{ time(v.at) }}</td>
              <td>
                <button class="link" @click="showHistory(v)">
                  查看{{ canEdit && v.version !== site.version ? '与回滚' : '' }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
    <Modal
      ref="dialog"
      v-if="modal && modal !== 'simulate'"
      :title="
        modal === 'ban' ? '添加封禁' : modal === 'history' ? '策略版本 v' + detail?.version : '发布新策略'
      "
      :busy="pending"
      :form-state="modal === 'ban' ? block : [!!code]"
      @close="open('')"
    >
      <form @submit.prevent="commit" class="stack">
        <template v-if="modal === 'ban'">
          <label class="field">
            类型
            <AdminSelect v-model="block.kind">
              <option value="ip">来源 IP</option>
              <option value="session">匿名会话</option>
              <option value="subject">匿名业务对象</option>
            </AdminSelect>
          </label>
          <FormField label="标识">
            <input
              v-model.trim="block.value"
              :placeholder="block.kind === 'ip' ? 'IPv4 或 IPv6 地址' : '接入方提供的匿名标识'"
              required
            />
            <small>仅保存带密钥的摘要，无法还原原始标识。</small>
          </FormField>
          <FormField label="有效时间（分钟）">
            <input type="number" v-model.number="block.minutes" min="1" max="525600" required />
          </FormField>
          <label class="field">
            备注
            <input v-model="block.note" maxlength="80" placeholder="请勿填写个人信息" />
          </label>
        </template>
        <template v-else>
          <div v-if="modal === 'history' && detail" class="details-list">
            <p class="small">当前版本 → 选中版本</p>
            <p v-if="!comparison.length" class="info-block">风险参数一致。</p>
            <div class="spread" v-for="field in comparison" :key="field.key">
              <span>{{ field.key }}</span>
              <b style="overflow-wrap: anywhere; max-width: 65%">{{ field.before }} → {{ field.after }}</b>
            </div>
          </div>
          <div
            v-if="canEdit && (modal === 'publish' || detail?.version !== site.version)"
            :aria-busy="!estimate && !error"
            class="info-block"
          >
            <b>生效范围</b>
            <p v-for="v in publishScope" :key="v.action">
              {{ v.action }} · 风险处置 {{ v.rollout }}% · {{ v.algorithm }} v{{ v.version }}（计算量
              {{ v.work }}）用于该动作的全部新挑战（100%）
            </p>
            <p>站点及动作硬性配额始终执行，不受灰度比例影响。</p>
            <b>发布前评估 · 近 7 天全部动作</b>
            <template v-if="estimate">
              <p>
                {{ estimate.sample }} 条样本 · 复核覆盖率
                {{ estimate.sample ? ((100 * estimate.reviewed) / estimate.sample).toFixed(1) + '%' : '—' }}
                · 预计改变 {{ estimate.changed }} 条处置
              </p>
              <p>
                预计追加验证 {{ estimate.after.step_up || 0 }} 条，拒绝
                {{ estimate.after.deny || 0 }} 条，涉及已确认正常样本 {{ estimate.affected }} /
                {{ estimate.normal }}。
              </p>
              <p>
                观察命中 {{ Object.values(estimate.observed).reduce((a, b) => a + b, 0) }} 次。未模拟硬限制
                {{ estimate.hard }} 条、计算耗时、用户行为及费用。
              </p>
            </template>
            <LoadingStatus v-else-if="!error">正在回放历史决策</LoadingStatus>
          </div>
          <OTP
            ref="otp"
            :disabled="pending"
            v-if="canEdit && (modal !== 'history' || detail?.version !== site.version)"
            v-model="code"
          />
          <p v-if="canEdit" class="notice warn">
            <CircleHelp />
            新策略会立即生效，进行中的验证需重新开始。回滚仅恢复风控参数，不改变站点来源和密钥。
          </p>
        </template>
        <div v-if="error" class="notice danger">{{ error }}</div>
        <div class="form-actions">
          <button class="btn" type="button" :disabled="pending" @click="dialog?.requestDismiss()">
            关闭
          </button>
          <button
            v-if="canEdit && (modal !== 'history' || detail?.version !== site.version)"
            class="btn primary"
            :disabled="pending || (modal !== 'ban' && !estimate)"
          >
            {{ modal === 'ban' ? '确认封禁' : modal === 'history' ? '回滚到此版本' : '确认发布' }}
          </button>
        </div>
      </form>
    </Modal>
  </div>
</template>
<style scoped>
.group {
  display: grid;
  grid-template-columns: minmax(180px, 0.72fr) 2fr;
  gap: 34px;
}
.group p {
  font-size: 13px;
  margin-top: 7px;
  line-height: 1.8;
}
.group input {
  font-variant-numeric: tabular-nums;
}
.save-row {
  position: sticky;
  bottom: 12px;
  z-index: 1;
  background: color-mix(in srgb, var(--surface) 92%, transparent);
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 14px 20px;
  box-shadow: var(--float);
  backdrop-filter: blur(8px);
}
.details-list .spread {
  font-size: 13px;
  padding: 6px 0;
  color: var(--dim);
}
@media (max-width: 800px) {
  .group {
    grid-template-columns: 1fr;
    gap: 23px;
  }
}
@media (max-width: 600px), (max-height: 520px) {
  .save-row {
    position: static;
    padding: 12px;
  }
}
</style>
