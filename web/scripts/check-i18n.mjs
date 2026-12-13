/**
 * Guards the dashboard's two message catalogs.
 *
 * - zh-CN is the source catalog; en must have exactly the same keys.
 * - A key must exist in exactly one group (the aggregator spreads groups into
 *   one flat object, so a duplicate would silently shadow another group).
 * - Every statically referenced key must exist.
 * - Template blocks must not keep hard-coded Chinese copy.
 *
 * Run with `pnpm --dir web run check:i18n`.
 */
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const webRoot = join(dirname(fileURLToPath(import.meta.url)), '..')
const srcRoot = join(webRoot, 'src')
const messagesRoot = join(srcRoot, 'i18n', 'messages')
const locales = ['zh-CN', 'en']

const errors = []
const warnings = []

function fail(message) {
  errors.push(message)
}

function warn(message) {
  warnings.push(message)
}

function walk(directory) {
  const entries = []
  for (const name of readdirSync(directory)) {
    const path = join(directory, name)
    if (statSync(path).isDirectory()) entries.push(...walk(path))
    else entries.push(path)
  }
  return entries
}

function readCatalog(locale, group) {
  const file = join(messagesRoot, locale, `${group}.ts`)
  const keys = new Map()
  const lines = readFileSync(file, 'utf8').split(/\r?\n/)
  let current = null
  let value = ''

  const flush = () => {
    if (!current) return
    const placeholders = new Set([...value.matchAll(/\{(\w+)\}/g)].map((match) => match[1]))
    keys.set(current.key, { line: current.line, placeholders })
  }

  lines.forEach((line, index) => {
    const match = /^\s*'([^']+)':\s*(.*)$/.exec(line)
    if (match) {
      flush()
      if (keys.has(match[1])) {
        fail(`${relative(webRoot, file)}:${index + 1}: duplicate key ${match[1]}`)
      }
      current = { key: match[1], line: index + 1 }
      value = match[2]
      return
    }
    if (current) value += `\n${line}`
  })
  flush()
  return keys
}

const groups = new Map()
for (const group of readdirSync(join(messagesRoot, 'zh-CN')).map((file) => file.replace(/\.ts$/, ''))) {
  const zh = readCatalog('zh-CN', group)
  const en = readCatalog('en', group)
  groups.set(group, zh)

  for (const [key, zhEntry] of zh) {
    const enEntry = en.get(key)
    if (!enEntry) {
      fail(`messages/en/${group}.ts: missing key ${key}`)
      continue
    }
    const zhPlaceholders = [...zhEntry.placeholders].sort().join(',')
    const enPlaceholders = [...enEntry.placeholders].sort().join(',')
    if (zhPlaceholders !== enPlaceholders) {
      fail(
        `messages/${group}.ts: placeholder mismatch for ${key}: zh [${zhPlaceholders}] vs en [${enPlaceholders}]`,
      )
    }
  }
  for (const key of en.keys()) {
    if (!zh.has(key)) fail(`messages/zh-CN/${group}.ts: missing key ${key}`)
  }
}

const owner = new Map()
for (const [group, keys] of groups) {
  for (const key of keys.keys()) {
    if (owner.has(key)) {
      fail(`key ${key} is defined in both ${owner.get(key)} and ${group}`)
    } else {
      owner.set(key, group)
    }
  }
}

const files = walk(srcRoot).filter((file) => {
  if (!/\.(vue|ts)$/.test(file)) return false
  if (file.startsWith(messagesRoot)) return false
  if (file.endsWith(join('assets', 'world-map.ts'))) return false
  return true
})

const used = new Set()
const references = [
  /(?<![\w$.])t\(\s*['"]([^'"]+)['"]/g,
  /errorMessage\([^,]+,\s*['"]([^'"]+)['"]/g,
  /labelKey:\s*['"]([^'"]+)['"]/g,
]

for (const file of files) {
  const text = readFileSync(file, 'utf8')
  const label = relative(webRoot, file)

  // Any quoted string that is a catalog key counts as a reference; this also
  // covers lookup tables such as FILTER_FIELD_KEYS.
  for (const match of text.matchAll(/['"]([a-zA-Z][\w.-]*)['"]/g)) {
    if (owner.has(match[1])) used.add(match[1])
  }
  for (const pattern of references) {
    for (const match of text.matchAll(pattern)) {
      if (!owner.has(match[1])) fail(`${label}: message key ${match[1]} does not exist`)
    }
  }

  const templateStart = text.indexOf('<template>')
  const templateEnd = text.lastIndexOf('</template>')
  if (templateStart >= 0 && templateEnd > templateStart) {
    const template = text.slice(templateStart + '<template>'.length, templateEnd)
    const withoutComments = template.replace(/<!--[\s\S]*?-->/g, '')
    withoutComments.split(/\r?\n/).forEach((line, index) => {
      if (/[\u3400-\u9fff]/.test(line)) {
        fail(`${label}: hard-coded Chinese in <template> near line ${index + 1}: ${line.trim()}`)
      }
    })
  }
}

for (const key of owner.keys()) {
  if (!used.has(key)) warn(`unused message key: ${key}`)
}

for (const message of warnings) process.stderr.write(`warning: ${message}\n`)
if (errors.length > 0) {
  for (const message of errors) process.stderr.write(`error: ${message}\n`)
  process.exit(1)
}
process.stdout.write(`i18n catalogs are consistent (${owner.size} keys, ${groups.size} groups)\n`)
