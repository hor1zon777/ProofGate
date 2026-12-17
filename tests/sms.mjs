import assert from 'node:assert/strict'
import { smsSender } from '../examples/sms.mjs'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
const dir = mkdtempSync(join(tmpdir(), 'proofgate-sms-'))
let calls = 0
const settings = {
  site: 'test',
  origin: 'https://example.org',
  file: join(dir, 'billing.sqlite'),
  price: 5,
  dailyBudget: 10,
  providerLimit: 3,
  failureLimit: 1,
  verify: async (v) => ({ ...v, success: v.token === 'ok' }),
  send: async () => {
    calls++
    return true
  },
}
const input = (operation, subject = operation) => ({ operation, subject, token: 'ok' })
let sender = smsSender(settings)
try {
  assert.equal(await sender.submit({ ...input('bad'), token: 'invalid' }), 'invalid')
  assert.equal(await sender.submit(input('a')), 'sent')
  assert.equal(await sender.submit(input('a')), 'duplicate')
  assert.equal(await sender.submit(input('b', 'a')), 'cooldown')
  const results = await Promise.all(['b', 'c', 'd'].map((id) => sender.submit(input(id))))
  assert.deepEqual(results.sort(), ['budget', 'budget', 'sent'])
  sender.close()
  sender = smsSender(settings)
  assert.equal(await sender.submit(input('e')), 'budget')
  assert.equal(calls, 2)
  sender.close()
  sender = smsSender({ ...settings, dailyBudget: 100, providerLimit: 2 })
  assert.equal(await sender.submit(input('f')), 'provider_limit')
  sender.close()
  sender = smsSender({
    ...settings,
    dailyBudget: 100,
    send: async () => {
      calls++
      throw Error('timeout')
    },
  })
  assert.equal(await sender.submit(input('g')), 'uncertain')
  assert.equal(await sender.submit(input('h')), 'circuit_open')
  assert.equal(calls, 3)
  console.log(
    'PASS SMS billing, persistent reservations, idempotency, cooldown, provider limit and circuit breaker',
  )
} finally {
  sender.close()
  rmSync(dir, { recursive: true, force: true })
}
