import { execFileSync } from 'node:child_process'
import { copyFileSync, readFileSync, writeFileSync, existsSync } from 'node:fs'
import { join, dirname } from 'node:path'
execFileSync(
  'cargo',
  [
    'build',
    '--locked',
    '--target',
    'wasm32-unknown-unknown',
    '--release',
    '--manifest-path',
    'wasm/Cargo.toml',
    '--target-dir',
    'wasm/target',
  ],
  {
    stdio: 'inherit',
    env: {
      ...process.env,
      CARGO_TARGET_WASM32_UNKNOWN_UNKNOWN_RUSTFLAGS: '-C link-arg=--max-memory=4194304',
    },
  },
)
copyFileSync('wasm/target/wasm32-unknown-unknown/release/pow_kdf.wasm', 'web/public/pow-kdf.wasm')
const crates = JSON.parse(
  execFileSync(
    'cargo',
    [
      'metadata',
      '--format-version',
      '1',
      '--locked',
      '--manifest-path',
      'wasm/Cargo.toml',
      '--filter-platform',
      'wasm32-unknown-unknown',
    ],
    { encoding: 'utf8' },
  ),
).packages
const notices = crates
  .filter((c) => c.source)
  .map((c) => {
    const dir = dirname(c.manifest_path)
    const file = existsSync(join(dir, 'LICENSE-MIT')) ? 'LICENSE-MIT' : 'LICENSE'
    return (
      c.name +
      ' ' +
      c.version +
      '\n' +
      readFileSync(join(dir, file), 'utf8')
        .replace(/[ \t\r]+$/gm, '')
        .trim()
    )
  })
writeFileSync('scripts/rust-notices.txt', notices.join('\n\n') + '\n')
