import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import assert from 'node:assert/strict'
const dirs = process.argv.slice(2)
assert(dirs.length, 'node tests/aggregate.mjs artifacts/performance/<batch-directory> ...')
const groups = new Map()
for (const dir of new Set(dirs)) {
  for (const file of readdirSync(dir).filter((x) => x.endsWith('.json'))) {
    const r = JSON.parse(readFileSync(join(dir, file), 'utf8'))
    for (const row of r.rows) {
      const key = [
        r.os,
        r.cpu.trim(),
        r.ramMiB,
        r.engine,
        r.version,
        r.mode,
        r.concurrency,
        row.algorithm,
        row.algorithmVersion,
        row.work,
        row.steps,
      ].join('/')
      if (!groups.has(key)) groups.set(key, [])
      groups.get(key).push(...row.runs)
    }
  }
}
function p95(rows, k) {
  const nums = rows
    .map((v) => v[k])
    .filter(Number.isFinite)
    .sort((a, b) => a - b)
  return nums[Math.ceil(nums.length * 0.95) - 1] ?? null
}
for (const [key, all] of groups) {
  const rows = all.filter((x) => x.outcome === 'solved')
  const phases = {}
  for (const k of ['compute', 'wait', 'issueMs', 'wasmMs', 'pausedMs', 'verifyMs']) phases[k] = p95(rows, k)
  const cache = [false, true].map((c) => {
    const samples = rows.filter((v) => v.cached === c)
    return { cached: c, count: samples.length, wasmP95: p95(samples, 'wasmMs') }
  })
  console.log(JSON.stringify({ key, samples: all.length, solved: rows.length, phases, cache }))
}
