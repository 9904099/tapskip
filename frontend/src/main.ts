import { createApp } from 'vue'
import App from './App.vue'
import { dispatch } from './lab'
import './style.css'

async function boot() {
  await window.previewReady
  const initial = await dispatch({ action: 'read', actor: 'board', revision: 0 })
  createApp(App, { initial }).mount('#app')
}

boot().catch((error) => {
  document.getElementById('app')!.textContent = `TapSkip 启动失败。${error.message}`
})
