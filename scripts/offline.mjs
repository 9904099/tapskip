// Package the same Go session model and Vue UI as an offline, single-file app.
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'

const goroot = execFileSync('go', ['env', 'GOROOT'], { encoding: 'utf8' }).trim()
const runtime = readFileSync(join(goroot, 'lib/wasm/wasm_exec.js'), 'utf8')
const payload = readFileSync('build/lab.wasm').toString('base64')
const js = readFileSync('frontend/dist/client.js', 'utf8')
const css = readFileSync('frontend/dist/style.css', 'utf8')
const page = readFileSync('frontend/dist/index.html', 'utf8')
const bootstrap = `${runtime}\nwindow.previewReady = (async function () {
  const go = new Go();
  const data = Uint8Array.from(atob('${payload}'), c => c.charCodeAt(0));
  const wasm = await WebAssembly.instantiate(data,go.importObject);
  go.run(wasm.instance);
  if (!window.tapSkipDispatch) throw new Error('请使用支持 WebAssembly 的现代浏览器');
})();`
const script = (source) => `<script>${source.replace(/<\/script/gi, '<\\/script')}</script>`
const html = page
  .replace(/<script [^>]*src="\.\/client.js"[^>]*><\/script>/, '')
  .replace(/<link [^>]*href="\.\/style.css"[^>]*>/, () => `<style>${css}</style>`)
  .replace('</body>', () => `${script(bootstrap)}${script(js)}</body>`)
if (html.includes('src="./client.js"') || !html.includes('<style>') || !html.includes('previewReady'))
  throw new Error('离线打包检查失败')
mkdirSync('out', { recursive: true })
writeFileSync('out/TapSkip-Lab.html', html)
