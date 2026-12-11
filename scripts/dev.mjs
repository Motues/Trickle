// Development runner: builds the Go binary, then starts the API and the Vite
// dev server together and forwards their output with [api]/[web] prefixes.
//
//   node scripts/dev.mjs
//
// Ctrl+C stops both. This exists because there is no cross-platform `&` in
// Makefiles and Windows has no `make` by default.

import { spawn, spawnSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const isWindows = process.platform === 'win32'
const pnpm = isWindows ? 'pnpm.cmd' : 'pnpm'
const binDir = path.join(root, 'bin')
const binPath = path.join(binDir, isWindows ? 'trickle-dev.exe' : 'trickle-dev')
const webDir = path.join(root, 'web')

const children = []
let shuttingDown = false

function log(prefix, line) {
  process.stdout.write(`[${prefix}] ${line}\n`)
}

function prefixStream(stream, prefix) {
  let buffer = ''
  stream.setEncoding('utf8')
  stream.on('data', chunk => {
    buffer += chunk
    const lines = buffer.split(/\r?\n/)
    buffer = lines.pop() ?? ''
    for (const line of lines) log(prefix, line)
  })
}

function spawnChild(prefix, command, args, options = {}) {
  const child = spawn(command, args, {
    cwd: root,
    stdio: ['ignore', 'pipe', 'pipe'],
    ...options,
  })

  child.stdout && prefixStream(child.stdout, prefix)
  child.stderr && prefixStream(child.stderr, prefix)
  child.on('exit', (code, signal) => {
    if (shuttingDown) return
    log(prefix, `exited (code=${code ?? 'null'} signal=${signal ?? 'null'}) — stopping`)
    shutdown(code ?? 1)
  })
  child.on('error', err => {
    log(prefix, `failed to start: ${err.message}`)
    shutdown(1)
  })

  children.push(child)
  return child
}

function killTree(child) {
  if (child.exitCode !== null || child.signalCode !== null) return
  if (isWindows) {
    spawnSync('taskkill', ['/pid', String(child.pid), '/T', '/F'], { stdio: 'ignore' })
  } else {
    child.kill('SIGTERM')
  }
}

function shutdown(code = 0) {
  if (shuttingDown) return
  shuttingDown = true
  for (const child of children) killTree(child)
  setTimeout(() => process.exit(code), 150)
}

process.on('SIGINT', () => shutdown(0))
process.on('SIGTERM', () => shutdown(0))

// pnpm is a .cmd shim on Windows, so it has to run through cmd.exe. Using
// shell:true instead would concatenate arguments unescaped (DEP0190).
function pnpmCommand(args) {
  if (isWindows) {
    return {
      command: process.env.ComSpec ?? 'cmd.exe',
      args: ['/d', '/s', '/c', `pnpm ${args.join(' ')}`],
    }
  }
  return { command: pnpm, args }
}

function main() {
  if (!existsSync(path.join(webDir, 'node_modules'))) {
    console.log('web/node_modules missing — running pnpm install first…')
    const install = pnpmCommand(['install'])
    const result = spawnSync(install.command, install.args, {
      cwd: webDir,
      stdio: 'inherit',
    })
    if (result.status !== 0) {
      console.error('pnpm install failed')
      process.exit(result.status ?? 1)
    }
  }

  console.log('building bin/trickle-dev…')
  const build = spawnSync('go', ['build', '-o', binPath, './cmd/trickle'], {
    cwd: root,
    stdio: 'inherit',
  })
  if (build.status !== 0) {
    console.error('go build failed')
    process.exit(build.status ?? 1)
  }

  spawnChild('api', binPath, ['-db', process.env.TRICKLE_DB ?? 'data.db'], {
    env: { ...process.env, TRICKLE_ADDR: process.env.TRICKLE_ADDR ?? '127.0.0.1:3000' },
  })

  const web = pnpmCommand(['run', 'dev'])
  spawnChild('web', web.command, web.args, { cwd: webDir })

  console.log('\n  API  http://127.0.0.1:3000\n  web  http://127.0.0.1:5173\n')
}

main()
