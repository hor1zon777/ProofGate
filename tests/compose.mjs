// Render the real Compose model without starting containers or reading the deployment's .env.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const dir = mkdtempSync(join(tmpdir(), 'proofgate-compose-'))
const envFile = join(dir, '.env')
const env = { ...process.env }
delete env.COMPOSE_PROFILES
delete env.PROOFGATE_ALPINE_MIRROR
const [bin, ...args] = process.env.COMPOSE_BIN ? [process.env.COMPOSE_BIN] : ['docker', 'compose']
function render(settings) {
  writeFileSync(envFile, settings)
  const output = execFileSync(
    bin,
    [...args, '-f', 'compose.yaml', '--env-file', envFile, 'config', '--format', 'json'],
    { env, encoding: 'utf8', windowsHide: true },
  )
  return JSON.parse(output).services
}
try {
  const { proofgate, updater } = render('')
  assert.ok(proofgate && updater, 'both services should start without profiles')
  assert.ok(!updater.profiles?.length)
  assert.equal(updater.build.target, 'updater')
  assert.equal(updater.build.args.ALPINE_MIRROR, '')
  assert.equal(render('PROOFGATE_ALPINE_MIRROR=\n').updater.build.args.ALPINE_MIRROR, '')
  assert.ok(updater.depends_on.proofgate)
  assert.equal(proofgate.environment.PROOFGATE_UPDATES, '1')
  const socket = '/var/run/docker.sock'
  assert.ok(updater.volumes.some((v) => v.target === socket))
  assert.ok(!proofgate.volumes.some((v) => v.target === socket))
  const mirror = 'https://mirrors.tuna.tsinghua.edu.cn/alpine'
  const configured = render('PROOFGATE_ALPINE_MIRROR=' + mirror + '\n')
  assert.equal(configured.updater.build.args.ALPINE_MIRROR, mirror)
  assert.deepEqual(configured.proofgate.build, proofgate.build)
  console.log('PASS default Compose services, socket isolation and Alpine mirror configuration')
} finally {
  rmSync(dir, { recursive: true, force: true })
}
