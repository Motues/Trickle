#!/usr/bin/env node
// Refreshes the country database compiled into the binary (see
// internal/collect/geo.go). DB-IP publishes a new Lite database on the first of
// every month; the checked-in copy goes stale, but only country attribution is
// affected, not collection.
//
// Usage:
//   node scripts/fetch-geoip.mjs            # current UTC month
//   node scripts/fetch-geoip.mjs --month 2026-11
//
// The file is DB-IP Lite, licensed CC BY 4.0. See NOTICE.md.

import { closeSync, createWriteStream, openSync, readSync } from 'node:fs'
import { mkdir, rename, rm, stat } from 'node:fs/promises'
import { get } from 'node:https'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { pipeline } from 'node:stream/promises'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const target = resolve(root, 'internal', 'collect', 'data', 'dbip-country-lite.mmdb.gz')

function currentMonth() {
  const now = new Date()
  return `${now.getUTCFullYear()}-${String(now.getUTCMonth() + 1).padStart(2, '0')}`
}

function parseMonth() {
  const index = process.argv.indexOf('--month')
  const value = index >= 0 ? process.argv[index + 1] : currentMonth()
  if (!/^\d{4}-(0[1-9]|1[0-2])$/.test(value ?? '')) {
    throw new Error(`invalid --month value: ${value}`)
  }
  return value
}

function download(url, destination, redirects = 5) {
  return new Promise((resolveDownload, rejectDownload) => {
    const request = get(url, { headers: { 'User-Agent': 'trickle-geoip-fetch' } }, (response) => {
      if (response.statusCode >= 300 && response.statusCode < 400 && response.headers.location) {
        response.resume()
        if (redirects <= 0) {
          rejectDownload(new Error(`too many redirects for ${url}`))
          return
        }
        resolveDownload(download(response.headers.location, destination, redirects - 1))
        return
      }
      if (response.statusCode !== 200) {
        response.resume()
        rejectDownload(new Error(`HTTP ${response.statusCode} for ${url}`))
        return
      }
      pipeline(response, createWriteStream(destination)).then(resolveDownload, rejectDownload)
    })
    request.setTimeout(120_000, () => request.destroy(new Error('download timed out')))
    request.on('error', rejectDownload)
  })
}

const month = parseMonth()
const url = `https://download.db-ip.com/free/dbip-country-lite-${month}.mmdb.gz`
const partial = `${target}.part`

await mkdir(dirname(target), { recursive: true })
process.stdout.write(`downloading ${url}\n`)
await download(url, partial)
await rename(partial, target)

const { size } = await stat(target)
const magic = Buffer.alloc(2)
const fd = openSync(target, 'r')
try {
  readSync(fd, magic, 0, 2, 0)
} finally {
  closeSync(fd)
}

if (magic[0] !== 0x1f || magic[1] !== 0x8b) {
  await rm(target, { force: true })
  throw new Error('downloaded file is not gzip data; refusing to keep it')
}

process.stdout.write(`wrote ${target} (${(size / 1024 / 1024).toFixed(2)} MiB)\n`)
process.stdout.write('rebuild the binary (make build) to embed the new database\n')
