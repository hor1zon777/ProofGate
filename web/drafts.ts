import type { Policy, Site } from './app'
export interface Draft {
  version: number
  base: Policy
  mine: Policy
}
export const draftPrefix = (user: string, site: string) => 'proofgate.draft.' + user + '.' + site + '.'
export const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value))
// The API omits optional fields. Restoring the displayed defaults, removing
// the last rule, or changing object key order should not create a draft.
export const budgetDefaults = { mobileBudget: 4000, mobileDuty: 70, desktopBudget: 5000, memoryKiB: 2048 }
const defaults: Record<string, unknown> = {
  ...budgetDefaults,
  algorithm: 'pbkdf2',
  algorithmVersion: 1,
  lowPower: false,
  from: '',
  until: '',
}
export function policySnapshot(policy: Policy) {
  return JSON.stringify(policy, (key, value) => {
    if (value === defaults[key]) return undefined
    if (Array.isArray(value)) return value.length ? value : undefined
    if (value && typeof value === 'object') {
      return Object.fromEntries(
        Object.keys(value)
          .sort()
          .map((k) => [k, value[k]]),
      )
    }
    return value
  })
}
export function readDraft(prefix: string): Draft | undefined {
  const key = Object.keys(sessionStorage)
    .filter((k) => k.startsWith(prefix))
    .sort((a, b) => Number(b.slice(prefix.length)) - Number(a.slice(prefix.length)))[0]
  if (key) return JSON.parse(sessionStorage.getItem(key)!)
}
export function clearDraft(prefix: string) {
  for (const key of Object.keys(sessionStorage)) if (key.startsWith(prefix)) sessionStorage.removeItem(key)
}
type Change = { field: string; before: unknown; mine: unknown; live: unknown; conflict: boolean }
// Lists (notably ordered rules) are atomic. Only merge distinct fields of
// existing overrides. Concurrent add/delete requires an explicit choice.
export function mergeDraft(saved: Draft, site: Site, choices: Record<string, string>) {
  const changes: Change[] = []
  const same = (x: unknown, y: unknown) => JSON.stringify(x) === JSON.stringify(y)
  const record = (x: unknown): x is Record<string, unknown> =>
    !!x && typeof x === 'object' && !Array.isArray(x)
  function merge(path: string, b: unknown, m: unknown, l: unknown): unknown {
    if (same(m, b) || same(m, l)) return l
    if (record(b) && record(m) && record(l)) {
      const result: Record<string, unknown> = {}
      for (const key of new Set([...Object.keys(l), ...Object.keys(m), ...Object.keys(b)])) {
        const field = path ? path + '.' + key : key
        if (field === 'overrides') {
          result[key] = merge(field, b[key] ?? {}, m[key] ?? {}, l[key] ?? {})
        } else if (path !== 'overrides' || site.actions.includes(key)) {
          result[key] = merge(field, b[key], m[key], l[key])
        }
      }
      return result
    }
    const conflict = !same(l, b)
    changes.push({ field: path, before: b, mine: m, live: l, conflict })
    return !conflict || choices[path] === 'mine' ? m : l
  }
  const policy = clone(merge('', saved.base, saved.mine, site.policy) as Policy)
  if (policy.overrides && !Object.keys(policy.overrides).length) delete policy.overrides
  return {
    policy,
    changes,
    removed: Object.keys(saved.mine.overrides || {}).filter((k) => !site.actions.includes(k)),
  }
}
