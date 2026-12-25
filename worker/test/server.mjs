// Starts the real Worker with `wrangler dev` on a new local D1 database.

import { execFileSync, spawn } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const root = join(import.meta.dirname, '..')
const wrangler = join(root, 'node_modules/wrangler/bin/wrangler.js')
const env = { ...process.env, CI: '1', WRANGLER_SEND_METRICS: 'false' }

export async function startWorker({ config, port, vars = {} }) {
  const state = mkdtempSync(join(tmpdir(), 'cloudhive-test-'))
  const common = ['--config', config, '--persist-to', state]
  const d1 = (...args) => execFileSync(process.execPath, [wrangler, 'd1', ...args, '--local', ...common], { cwd: root, env, stdio: 'pipe' })
  d1('migrations', 'apply', 'DB')

  const varArgs = Object.entries(vars).flatMap(([k, v]) => ['--var', `${k}:${v}`])
  const server = spawn(
    process.execPath,
    [wrangler, 'dev', ...common, ...varArgs, '--ip', '127.0.0.1', '--port', String(port), '--inspector-port', String(port + 1)],
    { cwd: root, env },
  )
  let output = ''
  server.stdout.on('data', (d) => (output += d))
  server.stderr.on('data', (d) => (output += d))

  const stop = async () => {
    if (server.exitCode === null) {
      const gone = new Promise((r) => server.once('exit', r))
      server.kill('SIGTERM')
      await gone
    }
    rmSync(state, { recursive: true, force: true })
  }

  const url = `http://127.0.0.1:${port}`
  for (let i = 0; i < 120 && server.exitCode === null; i++) {
    if (await fetch(`${url}/health`).then((r) => r.ok, () => false)) {
      return { url, stop, sql: (command) => d1('execute', 'DB', '--command', command) }
    }
    await new Promise((r) => setTimeout(r, 250))
  }
  await stop()
  throw new Error(`wrangler dev did not start:\n${output}`)
}
