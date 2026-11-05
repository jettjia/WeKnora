import { spawn } from 'node:child_process'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createServer as createNetServer } from 'node:net'
const frontend = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const repo = resolve(frontend, '..')
const scratch = await mkdtemp(resolve(tmpdir(), 'weknora-c3-'))
// No deployment VITE_* / ONTOLOGY_* values flow into this fixture.
const childEnv = Object.fromEntries(['PATH', 'HOME', 'TMPDIR', 'GOCACHE', 'GOMODCACHE', 'GOPATH', 'CGO_ENABLED', 'CC', 'CXX', 'LANG'].filter(key => process.env[key] !== undefined).map(key => [key, process.env[key]]))
for (const key of Object.keys(process.env)) if (key.startsWith('VITE_') || key.startsWith('ONTOLOGY_')) delete process.env[key]
const children = []
let vite
function run(command, args, env = {}) {
  const child = spawn(command, args, { cwd: repo, stdio: 'inherit', env: { ...childEnv, ...env } })
  const closed = new Promise(resolve => child.once('close', resolve))
  children.push({ child, closed })
  return { child, done: new Promise((resolve, reject) => { child.on('error', reject); child.on('exit', code => code === 0 ? resolve() : reject(new Error(`${command} exited ${code}`))) }) }
}
async function cleanup() {
  await vite?.close()
  for (const { child } of children) if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM')
  await Promise.race([Promise.all(children.map(c => c.closed)), new Promise(resolve => setTimeout(resolve, 1500))])
  for (const { child } of children) if (child.exitCode === null && child.signalCode === null) child.kill('SIGKILL')
  await Promise.all(children.map(c => c.closed))
  await rm(scratch, { recursive: true, force: true })
}
process.on('SIGINT', () => { cleanup().finally(() => process.exit(130)) })
process.on('SIGTERM', () => { cleanup().finally(() => process.exit(143)) })
try {
  await run('go', ['test', '-c', '-o', resolve(scratch, 'harness'), './internal/ontology']).done
  const ready = resolve(scratch, 'ready.json')
  const backend = run(resolve(scratch, 'harness'), ['-test.run=^TestC3BrowserHarness$', '-test.v', '-test.timeout=9m'], { C3_BROWSER_HARNESS: '1', C3_BROWSER_READY: ready })
  // Observe background failures without an unhandled promise rejection.
  let backendError
  backend.done.catch(error => { backendError = error })
  let fixture
  for (let i = 0; i < 400; i++) {
    if (backendError) throw backendError
    try { fixture = JSON.parse(await readFile(ready, 'utf8')); break } catch {}
    await new Promise(resolve => setTimeout(resolve, 50))
  }
  if (!fixture) throw new Error('C3 backend did not become ready')
  // Vite normalizes port=0 to 5173. Reserve an ephemeral loopback port,
  // release it, then strict-bind exactly that port (fail rather than reuse).
  const reservation = createNetServer()
  await new Promise(resolve => reservation.listen(0, '127.0.0.1', resolve))
  const port = reservation.address().port
  await new Promise(resolve => reservation.close(resolve))
  vite = await createServer({
    root: frontend, configFile: false, envDir: false, plugins: [vue()],
    resolve: { alias: { '@': resolve(frontend, 'src') } },
    optimizeDeps: { include: ['vue', 'pinia', 'vue-i18n', 'vue-router', 'tdesign-vue-next', 'tdesign-vue-next/es/locale/en_US', 'tdesign-icons-vue-next', 'axios'] },
    server: { host: '127.0.0.1', port, strictPort: true, hmr: false,
      proxy: { '/api': { target: fixture.url }, '/__c3': { target: fixture.url } } },
  })
  await vite.listen()
  const address = vite.httpServer.address()
  const origin = `http://127.0.0.1:${address.port}`
  console.log(`C3 ephemeral frontend ${origin}; backend ${fixture.url}; fresh SQLite; isolated Chrome`)
  await run(process.execPath, [resolve(frontend, 'node_modules/@playwright/test/cli.js'), 'test', '--config', resolve(frontend, 'e2e/ontology/playwright.config.ts')], { C3_ORIGIN: origin, C3_READY: ready }).done
  backend.child.kill('SIGTERM')
  await backend.done
} finally { await cleanup() }
