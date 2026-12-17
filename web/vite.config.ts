import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { resolve } from 'node:path'
import { readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
const root = import.meta.dirname
const wasm = readFileSync(resolve(root, 'public/pow-kdf.wasm'))
const fileName = 'assets/pow-kdf-' + createHash('sha256').update(wasm).digest('hex').slice(0, 24) + '.wasm'
export default defineConfig({
  root,
  define: { __KDF_URL__: JSON.stringify('/' + fileName) },
  plugins: [
    vue(),
    {
      name: 'versioned-wasm',
      generateBundle() {
        this.emitFile({ type: 'asset', fileName, source: wasm })
      },
    },
  ],
  build: {
    target: 'es2022',
    rolldownOptions: {
      output: {
        codeSplitting: { groups: [{ name: 'chart-renderer', test: /node_modules[\\/]zrender[\\/]/ }] },
      },
      input: {
        index: resolve(root, 'index.html'),
        admin: resolve(root, 'admin.html'),
        frame: resolve(root, 'frame.html'),
      },
    },
  },
})
