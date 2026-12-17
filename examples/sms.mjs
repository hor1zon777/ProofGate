// Server-side example, Node.js 22.13+. Use one persistent ledger per billing account.
// Resolve operation and subject from a trusted session. Never take the tariff,
// budget, provider or recipient from the browser.
import { DatabaseSync } from 'node:sqlite'

export function smsSender({
  file,
  site,
  origin,
  verify,
  send,
  price,
  dailyBudget,
  providerLimit,
  cooldown = 60,
  failureLimit = 3,
  breakSeconds = 300,
}) {
  if (
    ![price, dailyBudget, providerLimit, cooldown, failureLimit, breakSeconds].every(
      (v) => Number.isSafeInteger(v) && v >= 0,
    ) ||
    !price ||
    !failureLimit ||
    !breakSeconds ||
    !site ||
    !origin ||
    !file
  )
    throw Error('Invalid billing settings')
  const db = new DatabaseSync(file)
  db.exec(`PRAGMA busy_timeout=3000;
 CREATE TABLE IF NOT EXISTS sends(operation TEXT PRIMARY KEY, subject TEXT, at INTEGER, price INTEGER, state TEXT);
 CREATE INDEX IF NOT EXISTS sends_at ON sends(at);
 CREATE INDEX IF NOT EXISTS sends_subject ON sends(subject,at);
 CREATE TABLE IF NOT EXISTS breaker(id INTEGER PRIMARY KEY,failures INTEGER,until_at INTEGER);
 INSERT OR IGNORE INTO breaker VALUES(1,0,0);`)
  function atomic(fn) {
    db.exec('BEGIN IMMEDIATE')
    try {
      const value = fn()
      db.exec('COMMIT')
      return value
    } catch (e) {
      db.exec('ROLLBACK')
      throw e
    }
  }
  function reserve(operation, subject) {
    const now = Math.floor(Date.now() / 1000)
    if (db.prepare('SELECT 1 FROM sends WHERE operation=?').get(operation)) return 'duplicate'
    if (db.prepare('SELECT 1 FROM breaker WHERE until_at>?').get(now)) return 'circuit_open'
    if (db.prepare('SELECT 1 FROM sends WHERE subject=? AND at>?').get(subject, now - cooldown))
      return 'cooldown'
    const { spent, total } = db
      .prepare('SELECT coalesce(sum(price),0) spent,count(*) total FROM sends WHERE at>=?')
      .get(now - (now % 86400))
    if (spent > dailyBudget - price) return 'budget'
    if (total >= providerLimit) return 'provider_limit'
    db.prepare("INSERT INTO sends VALUES(?,?,?,?,'reserved')").run(operation, subject, now, price)
  }
  return {
    close: () => db.close(),
    async submit({ operation, subject, token }) {
      if (!operation || !subject || !token) return 'invalid'
      const expected = { site, origin, action: 'sms', operation }
      const v = await verify({ ...expected, token })
      if (v?.success !== true || !Object.entries(expected).every(([k, x]) => v[k] === x)) return 'invalid'
      const denied = atomic(() => reserve(operation, subject))
      if (denied) return denied
      // A timeout is ambiguous. Keep the reservation, reconcile with the
      // provider out of band, and never automatically repeat a paid call.
      let sent = false
      try {
        sent = (await send({ subject, idempotencyKey: operation })) === true
      } catch {}
      return atomic(() => {
        const status = sent ? 'sent' : 'uncertain'
        db.prepare('UPDATE sends SET state=? WHERE operation=?').run(status, operation)
        if (sent) db.exec('UPDATE breaker SET failures=0')
        else
          db.prepare(
            `UPDATE breaker SET failures=failures+1,
     until_at=CASE WHEN failures+1>=? THEN unixepoch()+? ELSE until_at END`,
          ).run(failureLimit, breakSeconds)
        return status
      })
    },
  }
}
