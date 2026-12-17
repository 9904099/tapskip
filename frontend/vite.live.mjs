import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  root: 'src/live',
  plugins: [vue()],
  build: { outDir: '../../dist2', emptyOutDir: true, target: 'es2020', modulePreload: false },
})
