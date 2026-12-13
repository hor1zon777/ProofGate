// Generate notices from the dependencies used by the release build.
import { execFileSync } from 'node:child_process'
import { readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
const go = (...args) => execFileSync('go', args, { encoding: 'utf8' }).trim()
const notices = []
const read = (file) => readFileSync(file, 'utf8').trim()
function include(packageName, dir) {
  const files = readdirSync(dir).filter((file) =>
    /^(licen[sc]e|copyrightnotice|notice|copying)([.-].*)?$/i.test(file),
  )
  if (!files.length) throw Error('Missing license for ' + packageName)
  notices.push(packageName + '\n\n' + files.map((name) => read(join(dir, name))).join('\n\n'))
}
include('Go ' + go('env', 'GOVERSION'), go('env', 'GOROOT'))
const modules = go(
  'list',
  '-deps',
  '-f',
  '{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}',
  './cmd/powcaptcha',
)
for (const line of [...new Set(modules.split(/\r?\n/))].sort()) {
  const [name, version, dir] = line.split('|')
  if (!version) continue
  if (name === 'github.com/altcha-org/altcha-lib-go/v2') {
    // The module subdirectory excludes the root license of the upstream tag.
    notices.push(
      name +
        ' ' +
        version +
        '\nhttps://github.com/altcha-org/altcha-lib-go/blob/' +
        version +
        '/LICENSE.txt\n\n' +
        read('scripts/altcha-lib-go-' + version + '-LICENSE.txt'),
    )
  } else include(name + ' ' + version, dir)
}
for (const name of [
  '@lucide/vue',
  '@vue/runtime-core',
  '@vue/runtime-dom',
  '@vue/shared',
  '@vue/reactivity',
  'vue',
  'echarts',
  'zrender',
  'qrcode.vue',
  'tslib',
]) {
  const dir = join('node_modules', name)
  const { version } = JSON.parse(read(join(dir, 'package.json')))
  include(name + ' ' + version, dir)
}
notices.push(read('scripts/rust-notices.txt'))
writeFileSync('THIRD_PARTY_NOTICES.txt', notices.join('\n\n' + '-'.repeat(72) + '\n\n') + '\n')
