#!/usr/bin/env node
// Builds web/src/assets/world-map.ts: country outlines projected with Robinson,
// clipped to 84°N..56°S, simplified with Ramer–Douglas–Peucker and normalised to
// a 1000-unit-wide viewBox.
//
//   node scripts/build-world-map.mjs
//
// Source: Natural Earth 110m admin-0 countries (public domain).
// Singapore, Hong Kong and Macao are absent from the 110m layer (too small), so
// those three features are read from Natural Earth 50m as a supplement.
//
// No dependencies outside Node's standard library.

import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { get } from 'node:https'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const OUTPUT_FILE = path.join(ROOT, 'web', 'src', 'assets', 'world-map.ts')

const SOURCE_110M =
  'https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_110m_admin_0_countries.geojson'
const SOURCE_50M =
  'https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_50m_admin_0_countries.geojson'

const VIEWBOX_WIDTH = 1000
const LAT_NORTH = 84
const LAT_SOUTH = -56
const SIMPLIFY_TOLERANCE = 0.45
// Outer rings whose bounding-box area is below this (in viewBox units²) are
// dropped, unless they are the country's largest polygon.
const MIN_ISLAND_BBOX_AREA = 0.08
const SUPPLEMENT_CODES = ['SG', 'HK', 'MO']

// ADM0_A3 → ISO 3166-1 alpha-2 fallbacks for features where both ISO_A2 fields
// are "-99". Natural Earth's ISO_A2_EH already covers France/Norway/Kosovo, but
// the table keeps the mapping explicit and also merges the two disputed
// territories into the ISO state they are commonly drawn with.
const ADM0_TO_ISO2 = {
  FRA: 'FR',
  NOR: 'NO',
  KOS: 'XK',
  SOL: 'SO',
  CYN: 'CY',
}

// Features that must not be rendered at all. Antarctica is entirely south of
// the latitude clip anyway; skipping it explicitly keeps the output stable if
// the source data changes.
const EXCLUDED_CODES = new Map([
  ['AQ', 'Antarctica is entirely south of -56°S (latitude clip)'],
])

const REQUIRED_CODES = [
  'CN', 'US', 'RU', 'JP', 'KR', 'IN', 'DE', 'FR', 'GB', 'IT', 'ES', 'BR', 'CA', 'MX',
  'AU', 'NZ', 'ID', 'TH', 'VN', 'SG', 'MY', 'PH', 'AR', 'CL', 'ZA', 'EG', 'NG', 'SA',
  'AE', 'IL', 'TR', 'UA', 'PL', 'NL', 'SE', 'NO', 'FI', 'DK', 'CH', 'AT', 'BE', 'PT',
  'GR', 'IE', 'IS', 'CZ', 'HU', 'RO', 'BG', 'RS', 'HR', 'SI', 'SK', 'LT', 'LV', 'EE',
  'BY', 'KZ', 'PK', 'BD', 'LK', 'NP', 'MM', 'KH', 'LA', 'MN', 'TW', 'HK', 'MO',
]

// Standard Robinson projection table, 5° steps from the equator to the pole.
// X is the length coefficient, Y the distance-from-equator coefficient.
const ROBINSON_LAT = [0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55, 60, 65, 70, 75, 80, 85, 90]
const ROBINSON_X = [
  1.0, 0.9986, 0.9954, 0.99, 0.9822, 0.973, 0.96, 0.9427, 0.9216, 0.8962,
  0.8679, 0.835, 0.7986, 0.7597, 0.7186, 0.6732, 0.6213, 0.5722, 0.5322,
]
const ROBINSON_Y = [
  0.0, 0.062, 0.124, 0.186, 0.248, 0.31, 0.372, 0.434, 0.4958, 0.5571,
  0.6176, 0.6769, 0.7346, 0.7903, 0.8435, 0.8936, 0.9394, 0.9761, 1.0,
]
// PROJ's Robinson normalisation constants; together they give the familiar
// ~1.97:1 world aspect ratio.
const ROBINSON_X_SCALE = 0.8487
const ROBINSON_Y_SCALE = 1.3523

const log = message => process.stdout.write(`[world-map] ${message}\n`)

function download(url, redirectsLeft = 5) {
  return new Promise((resolve, reject) => {
    const req = get(
      url,
      {
        headers: {
          'user-agent': 'trickle-world-map-builder',
          accept: 'application/geo+json',
          'accept-encoding': 'identity',
        },
      },
      res => {
        const { statusCode = 0, headers } = res
        if (statusCode >= 300 && statusCode < 400 && headers.location) {
          res.resume()
          if (redirectsLeft <= 0) {
            reject(new Error(`too many redirects for ${url}`))
            return
          }
          download(new URL(headers.location, url).href, redirectsLeft - 1).then(resolve, reject)
          return
        }
        if (statusCode !== 200) {
          res.resume()
          reject(new Error(`GET ${url} -> HTTP ${statusCode}`))
          return
        }
        const chunks = []
        res.on('data', chunk => chunks.push(chunk))
        res.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')))
        res.on('error', reject)
      },
    )
    req.on('error', reject)
    req.setTimeout(90_000, () => req.destroy(new Error(`timeout downloading ${url}`)))
  })
}

async function downloadWithRetry(url, attempts = 3) {
  let lastError
  for (let attempt = 1; attempt <= attempts; attempt += 1) {
    try {
      return await download(url)
    } catch (error) {
      lastError = error
      if (attempt < attempts) {
        log(`download failed (${error.message}); retrying (${attempt}/${attempts - 1})`)
        await new Promise(resolve => setTimeout(resolve, attempt * 1000))
      }
    }
  }
  throw lastError
}

function project(lon, lat) {
  const absLat = Math.min(Math.abs(lat), 90)
  let index = Math.min(Math.floor(absLat / 5), ROBINSON_LAT.length - 2)
  if (index < 0) index = 0
  const t = (absLat - ROBINSON_LAT[index]) / 5
  const xCoefficient = ROBINSON_X[index] + (ROBINSON_X[index + 1] - ROBINSON_X[index]) * t
  const yCoefficient = ROBINSON_Y[index] + (ROBINSON_Y[index + 1] - ROBINSON_Y[index]) * t
  return [
    ROBINSON_X_SCALE * ((lon * Math.PI) / 180) * xCoefficient,
    ROBINSON_Y_SCALE * yCoefficient * Math.sign(lat),
  ]
}

function samePoint(a, b) {
  return a[0] === b[0] && a[1] === b[1]
}

function dedupeConsecutive(points) {
  const out = []
  for (const point of points) {
    if (!out.length || !samePoint(out[out.length - 1], point)) out.push(point)
  }
  return out
}

// Drop the repeated closing vertex so rings can be treated as open vertex lists.
function openRing(ring) {
  const points = dedupeConsecutive(ring)
  if (points.length > 1 && samePoint(points[0], points[points.length - 1])) points.pop()
  return points
}

function intersectLatitude(from, to, latitude) {
  const dy = to[1] - from[1]
  if (dy === 0) return [to[0], latitude]
  const t = (latitude - from[1]) / dy
  return [from[0] + (to[0] - from[0]) * t, latitude]
}

// Sutherland–Hodgman clip of one ring against a single horizontal half-plane.
function clipHalfPlane(ring, latitude, keepAbove) {
  const kept = point => (keepAbove ? point[1] >= latitude : point[1] <= latitude)
  const out = []
  for (let i = 0; i < ring.length; i += 1) {
    const current = ring[i]
    const previous = ring[(i + ring.length - 1) % ring.length]
    const currentInside = kept(current)
    const previousInside = kept(previous)
    if (currentInside) {
      if (!previousInside) out.push(intersectLatitude(previous, current, latitude))
      out.push(current)
    } else if (previousInside) {
      out.push(intersectLatitude(previous, current, latitude))
    }
  }
  return dedupeConsecutive(out)
}

function clipToLatitudeBand(ring) {
  return clipHalfPlane(clipHalfPlane(ring, LAT_SOUTH, true), LAT_NORTH, false)
}

// Ramer–Douglas–Peucker on an open polyline.
function simplifyPolyline(points, tolerance) {
  if (points.length <= 2) return points
  const keep = new Uint8Array(points.length)
  keep[0] = 1
  keep[points.length - 1] = 1
  const stack = [[0, points.length - 1]]
  while (stack.length) {
    const [start, end] = stack.pop()
    const ax = points[start][0]
    const ay = points[start][1]
    const bx = points[end][0]
    const by = points[end][1]
    const dx = bx - ax
    const dy = by - ay
    const lengthSquared = dx * dx + dy * dy
    let farthest = -1
    let farthestIndex = -1
    for (let i = start + 1; i < end; i += 1) {
      const px = points[i][0]
      const py = points[i][1]
      const distance =
        lengthSquared === 0
          ? Math.hypot(px - ax, py - ay)
          : Math.abs(dy * px - dx * py + bx * ay - by * ax) / Math.sqrt(lengthSquared)
      if (distance > farthest) {
        farthest = distance
        farthestIndex = i
      }
    }
    if (farthest > tolerance && farthestIndex > start && farthestIndex < end) {
      keep[farthestIndex] = 1
      stack.push([start, farthestIndex], [farthestIndex, end])
    }
  }
  return points.filter((_, index) => keep[index] === 1)
}

function bboxDiagonal(points) {
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const [x, y] of points) {
    if (x < minX) minX = x
    if (x > maxX) maxX = x
    if (y < minY) minY = y
    if (y > maxY) maxY = y
  }
  return { minX, minY, maxX, maxY, width: maxX - minX, height: maxY - minY, diagonal: Math.hypot(maxX - minX, maxY - minY) }
}

function ringArea(points) {
  let sum = 0
  for (let i = 0; i < points.length; i += 1) {
    const [x1, y1] = points[i]
    const [x2, y2] = points[(i + 1) % points.length]
    sum += x1 * y2 - x2 * y1
  }
  return Math.abs(sum) / 2
}

function roundCoordinate(value) {
  const rounded = Math.round(value * 10) / 10
  return rounded === 0 ? 0 : rounded
}

function formatCoordinate(value) {
  return String(value)
}

// Simplify in viewBox space. The tolerance is capped for very small rings
// (Macao, Hong Kong, Singapore) so they cannot collapse into a point.
function simplifyRing(points, stats) {
  const closed = points.concat([points[0]])
  const { diagonal } = bboxDiagonal(points)
  const tolerance = Math.min(SIMPLIFY_TOLERANCE, Math.max(0.02, diagonal * 0.2))
  const simplified = simplifyPolyline(closed, tolerance)
  if (simplified.length > 1 && samePoint(simplified[0], simplified[simplified.length - 1])) {
    simplified.pop()
  }
  stats.pointsBefore += points.length
  stats.pointsAfter += simplified.length
  return simplified
}

function roundRing(points) {
  const rounded = []
  for (const [x, y] of points) {
    const point = [roundCoordinate(x), roundCoordinate(y)]
    if (!rounded.length || !samePoint(rounded[rounded.length - 1], point)) rounded.push(point)
  }
  if (rounded.length > 1 && samePoint(rounded[0], rounded[rounded.length - 1])) rounded.pop()
  return rounded
}

function isValidIso2(code) {
  return typeof code === 'string' && /^[A-Z]{2}$/.test(code)
}

function resolveIso2(properties) {
  if (isValidIso2(properties.ISO_A2_EH)) return properties.ISO_A2_EH
  if (isValidIso2(properties.ISO_A2)) return properties.ISO_A2
  const fallback = ADM0_TO_ISO2[properties.ADM0_A3]
  return isValidIso2(fallback) ? fallback : null
}

const countries = new Map()
const unmapped = []
const excluded = []
const emptyAfterClip = []
const fallbackUsed = []
const stats = {
  features: 0,
  inputRings: 0,
  polygonsSkipped: 0,
  degenerateRings: 0,
  pointsBefore: 0,
  pointsAfter: 0,
  droppedIslandPolygons: 0,
  droppedPolygons: 0,
  outputRings: 0,
  supplemented: [],
}

function collectFeature(feature, source) {
  stats.features += 1
  const properties = feature.properties
  const name = properties.NAME || properties.NAME_LONG || properties.ADM0_A3
  const code = resolveIso2(properties)

  if (!code) {
    unmapped.push({ name, adm0: properties.ADM0_A3, source })
    return
  }
  if (EXCLUDED_CODES.has(code)) {
    excluded.push({ code, name, reason: EXCLUDED_CODES.get(code) })
    return
  }
  if (code !== properties.ISO_A2_EH && code !== properties.ISO_A2) {
    fallbackUsed.push({ name, adm0: properties.ADM0_A3, code })
  }

  const geometry = feature.geometry
  if (!geometry) return
  const polygons = geometry.type === 'Polygon' ? [geometry.coordinates] : geometry.coordinates
  const collected = []

  for (const polygon of polygons) {
    const outerRaw = openRing(polygon[0])
    stats.inputRings += 1
    if (outerRaw.length < 3) {
      stats.degenerateRings += 1
      stats.polygonsSkipped += 1
      continue
    }
    const outerClipped = openRing(clipToLatitudeBand(outerRaw))
    if (outerClipped.length < 3) {
      stats.polygonsSkipped += 1
      continue
    }
    const rings = [outerClipped.map(([lon, lat]) => project(lon, lat))]

    for (let i = 1; i < polygon.length; i += 1) {
      stats.inputRings += 1
      const holeRaw = openRing(polygon[i])
      if (holeRaw.length < 3) {
        stats.degenerateRings += 1
        continue
      }
      const holeClipped = openRing(clipToLatitudeBand(holeRaw))
      if (holeClipped.length < 3) {
        stats.degenerateRings += 1
        continue
      }
      rings.push(holeClipped.map(([lon, lat]) => project(lon, lat)))
    }
    collected.push(rings)
  }

  if (!collected.length) {
    emptyAfterClip.push({ code, name })
    return
  }

  let country = countries.get(code)
  if (!country) {
    country = { code, names: new Set(), polygons: [] }
    countries.set(code, country)
  }
  country.names.add(name)
  for (const rings of collected) country.polygons.push(rings)
}

function addSupplementalFeatures(features, neededCodes) {
  for (const feature of features) {
    const code = resolveIso2(feature.properties)
    if (!neededCodes.has(code)) continue
    const before = countries.get(code)?.polygons.length ?? 0
    collectFeature(feature, 'ne_50m')
    const after = countries.get(code)?.polygons.length ?? 0
    if (after > before) {
      stats.supplemented.push(code)
      neededCodes.delete(code)
    }
  }
}

function buildPaths() {
  // Global projected bounds decide the viewBox and the scale.
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const country of countries.values()) {
    for (const rings of country.polygons) {
      for (const [x, y] of rings[0]) {
        if (x < minX) minX = x
        if (x > maxX) maxX = x
        if (y < minY) minY = y
        if (y > maxY) maxY = y
      }
    }
  }
  if (!Number.isFinite(minX)) throw new Error('no geometry left after clipping')

  const scale = VIEWBOX_WIDTH / (maxX - minX)
  const height = Math.ceil((maxY - minY) * scale * 10) / 10

  const transform = ([x, y]) => [(x - minX) * scale, (maxY - y) * scale]
  const sortedCodes = [...countries.keys()].sort()
  const paths = {}

  for (const code of sortedCodes) {
    const country = countries.get(code)
    const polygons = []
    let maxArea = -1
    let maxAreaIndex = -1

    for (const rings of country.polygons) {
      const outer = roundRing(simplifyRing(rings[0].map(transform), stats))
      if (outer.length < 3) {
        stats.degenerateRings += 1
        stats.polygonsSkipped += 1
        continue
      }
      const holes = []
      for (let i = 1; i < rings.length; i += 1) {
        const hole = roundRing(simplifyRing(rings[i].map(transform), stats))
        if (hole.length < 3) {
          stats.degenerateRings += 1
          continue
        }
        holes.push(hole)
      }
      const bounds = bboxDiagonal(outer)
      const area = ringArea(outer)
      if (area > maxArea) {
        maxArea = area
        maxAreaIndex = polygons.length
      }
      polygons.push({ outer, holes, bboxArea: bounds.width * bounds.height })
    }

    if (!polygons.length) {
      // Should not happen: the largest polygon is always kept below. Guard
      // against silently emitting an empty path.
      throw new Error(`no usable polygons for ${code} (${[...country.names].join(', ')})`)
    }

    const kept = polygons.filter((polygon, index) => {
      const isLargest = index === maxAreaIndex
      if (!isLargest && polygon.bboxArea < MIN_ISLAND_BBOX_AREA) {
        stats.droppedIslandPolygons += 1
        return false
      }
      return true
    })
    stats.droppedPolygons += polygons.length - kept.length

    const subpaths = []
    for (const polygon of kept) {
      for (const ring of [polygon.outer, ...polygon.holes]) {
        const [firstX, firstY] = ring[0]
        let pathData = `M${formatCoordinate(firstX)} ${formatCoordinate(firstY)}`
        for (let i = 1; i < ring.length; i += 1) {
          pathData += `L${formatCoordinate(ring[i][0])} ${formatCoordinate(ring[i][1])}`
        }
        subpaths.push(`${pathData}Z`)
        stats.outputRings += 1
      }
    }

    if (!subpaths.length) throw new Error(`empty path for ${code}`)
    paths[code] = subpaths.join('')
  }

  return { paths, viewBox: `0 0 ${VIEWBOX_WIDTH} ${height}` }
}

function renderTypeScript(paths, viewBox) {
  const body = JSON.stringify(paths, null, 2)
  return [
    '// Generated by scripts/build-world-map.mjs; data: Natural Earth 110m (public domain)',
    '// Do not edit by hand. Regenerate with `node scripts/build-world-map.mjs`.',
    '// SG/HK/MO are supplemented from Natural Earth 50m (omitted by the 110m layer).',
    '// Rings are combined into one path per country; render with fill-rule="evenodd" to keep holes hollow.',
    '',
    `export const WORLD_MAP_VIEWBOX = '${viewBox}'`,
    '',
    'export const WORLD_MAP_PATHS: Readonly<Record<string, string>> = ' + body,
    '',
  ].join('\n')
}

function validateOutput(tsSource) {
  const objectStart = tsSource.indexOf('{')
  const objectEnd = tsSource.lastIndexOf('}')
  if (objectStart < 0 || objectEnd <= objectStart) throw new Error('cannot locate path object in output')
  const parsed = JSON.parse(tsSource.slice(objectStart, objectEnd + 1))
  const codes = Object.keys(parsed)

  if (codes.join(',') !== [...codes].sort().join(',')) {
    throw new Error('country codes are not sorted')
  }
  for (const code of codes) {
    if (!/^[A-Z]{2}$/.test(code)) throw new Error(`invalid ISO code in output: ${code}`)
    if (typeof parsed[code] !== 'string' || !parsed[code].startsWith('M') || !parsed[code].endsWith('Z')) {
      throw new Error(`invalid path for ${code}`)
    }
  }
  if (Object.hasOwn(parsed, 'AQ')) throw new Error('Antarctica (AQ) must not be present')
  const missing = REQUIRED_CODES.filter(code => !parsed[code])
  if (missing.length) throw new Error(`required countries missing from output: ${missing.join(', ')}`)

  const viewBoxMatch = tsSource.match(/WORLD_MAP_VIEWBOX = '([^']+)'/)
  if (!viewBoxMatch) throw new Error('WORLD_MAP_VIEWBOX export not found')
  return { parsed, codes, viewBox: viewBoxMatch[1] }
}

async function main() {
  log(`downloading ${SOURCE_110M}`)
  const source110m = JSON.parse(await downloadWithRetry(SOURCE_110M))
  if (!Array.isArray(source110m.features)) throw new Error('110m source has no features array')

  for (const feature of source110m.features) collectFeature(feature, 'ne_110m')

  const missingSupplement = SUPPLEMENT_CODES.filter(code => !countries.has(code))
  if (missingSupplement.length) {
    log(`110m layer omits ${missingSupplement.join(', ')}; downloading ${SOURCE_50M}`)
    const source50m = JSON.parse(await downloadWithRetry(SOURCE_50M))
    if (!Array.isArray(source50m.features)) throw new Error('50m source has no features array')
    addSupplementalFeatures(source50m.features, new Set(missingSupplement))
    const stillMissing = missingSupplement.filter(code => !countries.has(code))
    if (stillMissing.length) throw new Error(`supplemental source still missing: ${stillMissing.join(', ')}`)
  }

  if (unmapped.length) {
    for (const entry of unmapped) {
      log(`UNMAPPED feature: ${entry.name} (ADM0_A3=${entry.adm0}, source=${entry.source})`)
    }
    throw new Error(`${unmapped.length} feature(s) have no ISO 3166-1 alpha-2 code`)
  }

  for (const entry of fallbackUsed) {
    log(`mapped ${entry.name}: ADM0_A3 ${entry.adm0} -> ${entry.code}`)
  }
  for (const entry of excluded) {
    log(`excluded ${entry.code} ${entry.name}: ${entry.reason}`)
  }
  for (const entry of emptyAfterClip) {
    log(`dropped ${entry.code} ${entry.name}: no geometry inside ${LAT_SOUTH}..${LAT_NORTH}° latitude band`)
  }

  const { paths, viewBox } = buildPaths()
  const output = renderTypeScript(paths, viewBox)

  mkdirSync(path.dirname(OUTPUT_FILE), { recursive: true })
  writeFileSync(OUTPUT_FILE, output, 'utf8')

  const written = readFileSync(OUTPUT_FILE, 'utf8')
  const { parsed, codes, viewBox: verifiedViewBox } = validateOutput(written)
  const bytes = Buffer.byteLength(written, 'utf8')

  const reduction = stats.pointsBefore
    ? `${stats.pointsBefore} -> ${stats.pointsAfter} (${((1 - stats.pointsAfter / stats.pointsBefore) * 100).toFixed(1)}% fewer)`
    : 'n/a'

  log(`countries: ${codes.length}`)
  log(`viewBox: ${verifiedViewBox}`)
  log(`bytes: ${bytes} (${(bytes / 1024).toFixed(1)} KiB)`)
  log(`source features processed: ${stats.features}`)
  log(`rings: ${stats.inputRings} input, ${stats.outputRings} emitted`)
  log(`dropped island polygons (< ${MIN_ISLAND_BBOX_AREA} u²): ${stats.droppedIslandPolygons}`)
  log(`dropped/degenerate rings: ${stats.degenerateRings}`)
  log(`simplified points: ${reduction}`)
  log(`supplemented: ${stats.supplemented.length ? stats.supplemented.join(', ') : 'none'}`)
  log(`wrote ${path.relative(ROOT, OUTPUT_FILE)}`)

  if (bytes > 180 * 1024) throw new Error(`output is ${bytes} bytes, over the 180 KiB budget`)
  if (bytes > 150 * 1024) log(`WARNING: output is over the 150 KiB target (${(bytes / 1024).toFixed(1)} KiB)`)
  if (codes.length !== Object.keys(parsed).length) throw new Error('duplicate country codes in output')

  log('OK: all required country paths present, no AQ')
}

main().catch(error => {
  process.stderr.write(`[world-map] FAILED: ${error.stack || error.message}\n`)
  process.exitCode = 1
})
