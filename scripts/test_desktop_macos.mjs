// Run against the extracted bundle, in a fresh profile. Never change host proxy settings.
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { existsSync, mkdtempSync, rmSync, statSync } from 'node:fs'
import { createServer, get } from 'node:http'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { createInterface } from 'node:readline'
import { setTimeout as delay } from 'node:timers/promises'

const contents = resolve(process.argv[2], 'Contents')
const bin = name => join(contents, 'MacOS', name)
for (const file of ['rulesets/geosite-cn.srs', 'sb-dashboard/index.html', 'HacBox.icns', 'licenses/LICENSE', 'licenses/NOTICE']) {
  assert.ok(statSync(join(contents, 'Resources', file)).size > 0, file)
}
const data = mkdtempSync(join(tmpdir(), 'HacBox smoke 测试 '))
const cli = (...args) => execFileSync(bin('hacbox-cli'), ['--data-dir', data, ...args], {encoding: 'utf8', timeout: 10000})
const origin = createServer((req, res) => res.end('HacBox local smoke test'))
async function listen(server) {
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  return server.address().port
}

async function checkCore() {
  const port = await listen(origin)
  const reservation = createServer()
  const mixedPort = await listen(reservation)
  reservation.close()
  const core = spawn(bin('hacbox-core'), ['--stdio', '--data-dir', data], {stdio: ['pipe', 'pipe', 'inherit']})
  const closed = once(core, 'close')
  const lines = createInterface({ input: core.stdout })[Symbol.asyncIterator]()
  let id = 0
  async function call(method, params = {}) {
    core.stdin.write(JSON.stringify({jsonrpc: '2.0', id: ++id, method, params}) + '\n')
    for (;;) {
      const { value, done } = await lines.next()
      assert.ok(!done, 'core exited during ' + method)
      const response = JSON.parse(value)
      if (response.id !== id) continue
      assert.equal(response.error, undefined, response.error?.message)
      return response.result
    }
  }
  const timeout = setTimeout(() => core.kill('SIGKILL'), 60000)
  try {
    assert.ok((await call('ping')).pong)
    const state = await call('state/get')
    assert.equal(state.privilege.platform, process.platform)
    const settings = {
      systemProxyEnabled: false, autoConnect: false, outboundMode: 'DIRECT', mixedPort,
      agentControl: {enabled: true, permission: 'readonly'}
    }
    const saved = await call('settings/update', {settings, fields: Object.keys(settings)})
    assert.equal(saved.settings.systemProxyEnabled, false)
    assert.equal(saved.settings.agentControl.permission, 'readonly')
    assert.equal((await call('core/start')).status.state, 'RUNNING')
    const response = await new Promise((resolve, reject) => {
      get({hostname: '127.0.0.1', port: mixedPort, path: 'http://127.0.0.1:' + port + '/'}, resolve)
        .on('error', reject)
    })
    let body = ''
    for await (const chunk of response) body += chunk
    assert.equal(body, 'HacBox local smoke test')
    assert.equal((await call('core/stop')).status.state, 'STOPPED')
  } finally {
    core.stdin.end()
    const [code] = await closed
    clearTimeout(timeout)
    assert.equal(code, 0)
  }
}

async function checkDesktop() {
  // The desktop must start the bundled core and use the profile just saved via RPC.
  const endpoint = join(data, 'agent-endpoint.json')
  assert.ok(!existsSync(endpoint))
  const gui = spawn(bin('HacBox'), ['--data-dir', data, '--renderer', 'cpu'], {stdio: 'inherit'})
  const closed = once(gui, 'close')
  try {
    for (let n = 0; n < 150 && !existsSync(endpoint); n++) {
      assert.equal(gui.exitCode, null, 'desktop exited at launch')
      await delay(200)
    }
    assert.ok(existsSync(endpoint), 'desktop did not establish a core session')
    assert.ok(JSON.parse(cli('status', '--json')).data)
    await delay(1500)
    assert.equal(gui.exitCode, null)
    assert.equal(gui.signalCode, null)
  } finally {
    gui.kill()
    const timeout = setTimeout(() => gui.kill('SIGKILL'), 5000)
    await closed
    clearTimeout(timeout)
  }
}

try {
  console.log(cli('--version').trim())
  await checkCore()
  await checkDesktop()
  console.log('Bundle startup, local mixed proxy, CLI and RPC passed.')
} finally {
  origin.close()
  rmSync(data, {force: true, recursive: true})
}
