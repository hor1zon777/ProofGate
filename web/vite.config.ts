import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { resolve } from 'node:path'
const root = import.meta.dirname
export default defineConfig({
  root,
  plugins: [vue()],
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
