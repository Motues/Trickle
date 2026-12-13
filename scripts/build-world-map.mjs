#!/usr/bin/env node
// Builds web/src/assets/world-map.ts: country outlines projected with the
// Miller cylindrical projection, clipped to 84°N..56°S, simplified with
// Ramer–Douglas–Peucker and normalised to a 1000-unit-wide viewBox.
//
// Miller keeps the low latitudes close to plate carrée while compressing the
// high latitudes, so Greenland and northern Russia no longer dominate the map.
// Unlike Mercator it does not inflate the poles, which keeps the dashboard map
// readable without zooming.
//
// Besides the country fills the output carries two extra layers that Chinese
// maps are expected to show over the South China Sea:
//   - WORLD_MAP_SEA_LINE: the nine-dash line, from Natural Earth's 10m
//     "admin_0_boundary_lines_maritime_indicator_chn" layer (9 segments).
//   - WORLD_MAP_ISLANDS: the Paracel/Spratly groups and Scarborough Reef, whose
//     real outlines are far below one pixel at this scale and are therefore
//     drawn as small markers.
//
//   node scripts/build-world-map.mjs
//
// Source: Natural Earth 110m admin-0 countries (public domain).
// Singapore, Hong Kong and Macao are absent from the 110m layer (too small), so
// those three features are read from Natural Earth 50m as a supplement.
//
// Set WORLD_MAP_110M / WORLD_MAP_50M / WORLD_MAP_10M / WORLD_MAP_CHN_MARITIME to
// local GeoJSON paths to regenerate offline, for example behind a proxy that
// blocks Node's HTTPS client.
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
const SOURCE_10M =
  'https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_10m_admin_0_countries.geojson'
const SOURCE_CHN_MARITIME =
  'https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_10m_admin_0_boundary_lines_maritime_indicator_chn.geojson'
const LOCAL_110M = process.env.WORLD_MAP_110M || ''
const LOCAL_50M = process.env.WORLD_MAP_50M || ''
const LOCAL_10M = process.env.WORLD_MAP_10M || ''
const LOCAL_CHN_MARITIME = process.env.WORLD_MAP_CHN_MARITIME || ''

const VIEWBOX_WIDTH = 1000
const LAT_NORTH = 84
const LAT_SOUTH = -56
const SIMPLIFY_TOLERANCE = 0.45
// Outer rings whose bounding-box area is below this (in viewBox units²) are
// dropped, unless they are the country's largest polygon.
const MIN_ISLAND_BBOX_AREA = 0.08
const SUPPLEMENT_CODES = ['SG', 'HK', 'MO']

// South China Sea island groups. The 10m layer carries the Paracels inside the
// China feature and the Spratlys / Scarborough Reef as their own features; all
// of them are below the island-area threshold, so they become markers instead
// of fills.
const SCS_BOX = { west: 105, east: 123, south: 2, north: 18 }
const SCS_GROUP_LABELS = {
  CHN: '西沙群岛',
  PGA: '南沙群岛',
  SCR: '黄岩岛',
}
// Marker radius in viewBox units: ~3px at the dashboard's 940px map width, and
// it scales with the zoom so the reefs become visible when zoomed in.
const SCS_MARKER_RADIUS = 3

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

// Miller cylindrical: longitude maps linearly, latitude through
// 1.25·asinh(tan(0.8φ)). That is the plate carrée shape with the poles pulled
// in, so the map stays a clean rectangle the dashboard can zoom and pan.
function project(lon, lat) {
  const clamped = Math.max(-90, Math.min(90, lat))
  const phi = (clamped * Math.PI) / 180
  return [(lon * Math.PI) / 180, 1.25 * Math.asinh(Math.tan(0.8 * phi))]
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

function bboxLonLat(ring) {
  let minLon = Infinity
  let minLat = Infinity
  let maxLon = -Infinity
  let maxLat = -Infinity
  for (const [lon, lat] of ring) {
    if (lon < minLon) minLon = lon
    if (lon > maxLon) maxLon = lon
    if (lat < minLat) minLat = lat
    if (lat > maxLat) maxLat = lat
  }
  return { minLon, maxLon, minLat, maxLat }
}

// The reefs of the South China Sea are far smaller than one pixel at this
// scale, so instead of filling invisible polygons each group collapses into a
// single marker at the centre of its islets. The China feature carries the
// Paracels; the Spratlys and Scarborough Reef are separate 10m features.
function collectIslandGroups(features10m) {
  const groups = new Map()
  for (const feature of features10m) {
    const label = SCS_GROUP_LABELS[feature.properties.ADM0_A3]
    if (!label || !feature.geometry) continue
    const polygons =
      feature.geometry.type === 'Polygon' ? [feature.geometry.coordinates] : feature.geometry.coordinates
    for (const polygon of polygons) {
      const ring = polygon[0]
      if (!ring || ring.length < 3) continue
      const box = bboxLonLat(ring)
      const inside =
        box.minLon > SCS_BOX.west &&
        box.maxLon < SCS_BOX.east &&
        box.minLat > SCS_BOX.south &&
        box.maxLat < SCS_BOX.north
      if (!inside) continue
      const group = groups.get(label) ?? { label, lon: 0, lat: 0, count: 0 }
      group.lon += (box.minLon + box.maxLon) / 2
      group.lat += (box.minLat + box.maxLat) / 2
      group.count += 1
      groups.set(label, group)
    }
  }
  return [...groups.values()]
    .map(group => ({ label: group.label, lon: group.lon / group.count, lat: group.lat / group.count }))
    .sort((a, b) => b.lat - a.lat)
}

// The nine-dash line is stored as nine separate LineStrings; keeping them
// separate subpaths reproduces the dashes without a dash pattern.
function buildSeaLine(features, toViewBox) {
  const segments = []
  for (const feature of features) {
    if (!feature.geometry || !feature.geometry.coordinates) continue
    const lines =
      feature.geometry.type === 'LineString'
        ? [feature.geometry.coordinates]
        : feature.geometry.coordinates
    for (const line of lines) {
      const points = dedupeConsecutive(
        line
          .map(([lon, lat]) => toViewBox(project(lon, lat)))
          .map(([x, y]) => [roundCoordinate(x), roundCoordinate(y)]),
      )
      if (points.length < 2) continue
      let pathData = `M${formatCoordinate(points[0][0])} ${formatCoordinate(points[0][1])}`
      for (let i = 1; i < points.length; i += 1) {
        pathData += `L${formatCoordinate(points[i][0])} ${formatCoordinate(points[i][1])}`
      }
      segments.push(pathData)
    }
  }
  if (!segments.length) throw new Error('maritime indicator layer produced no line segments')
  return segments.join('')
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

  const toViewBox = ([x, y]) => [(x - minX) * scale, (maxY - y) * scale]
  const transform = toViewBox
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

  return { paths, viewBox: `0 0 ${VIEWBOX_WIDTH} ${height}`, toViewBox }
}

function renderTypeScript(paths, seaLine, islands, viewBox) {
  const body = JSON.stringify(paths, null, 2)
  const islandBody = JSON.stringify(islands, null, 2)
  return [
    '// Generated by scripts/build-world-map.mjs; data: Natural Earth 110m (public domain)',
    '// Do not edit by hand. Regenerate with `node scripts/build-world-map.mjs`.',
    '// SG/HK/MO are supplemented from Natural Earth 50m (omitted by the 110m layer).',
    '// The nine-dash line comes from Natural Earth 10m admin_0_boundary_lines_maritime_indicator_chn.',
    '// Rings are combined into one path per country; render with fill-rule="evenodd" to keep holes hollow.',
    '',
    `export const WORLD_MAP_VIEWBOX = '${viewBox}'`,
    '',
    'export const WORLD_MAP_PATHS: Readonly<Record<string, string>> = ' + body,
    '',
    '/** The nine-dash line over the South China Sea. Draw it as a stroke, never filled. */',
    `export const WORLD_MAP_SEA_LINE = '${seaLine}'`,
    '',
    'export interface MapIslandMarker {',
    '  /** Chinese label shown in the tooltip and the accessible name. */',
    '  readonly label: string',
    '  readonly x: number',
    '  readonly y: number',
    '  readonly r: number',
    '}',
    '',
    'export const WORLD_MAP_ISLANDS: readonly MapIslandMarker[] = ' + islandBody,
    '',
  ].join('\n')
}

// Returns the balanced `open`..`close` slice that starts at or after `from`.
function sliceBalanced(source, from, open, close) {
  const start = source.indexOf(open, from)
  if (start < 0) throw new Error(`cannot find ${open} in output`)
  let depth = 0
  let inString = false
  for (let i = start; i < source.length; i += 1) {
    const char = source[i]
    if (inString) {
      if (char === '\\') i += 1
      else if (char === '"') inString = false
      continue
    }
    if (char === '"') inString = true
    else if (char === open) depth += 1
    else if (char === close) {
      depth -= 1
      if (depth === 0) return source.slice(start, i + 1)
    }
  }
  throw new Error(`unbalanced ${open} in output`)
}

function validateOutput(tsSource) {
  const pathsMarker = 'export const WORLD_MAP_PATHS: Readonly<Record<string, string>> = '
  const pathsAt = tsSource.indexOf(pathsMarker)
  if (pathsAt < 0) throw new Error('WORLD_MAP_PATHS export not found')
  const parsed = JSON.parse(sliceBalanced(tsSource, pathsAt, '{', '}'))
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

  const seaLineMatch = tsSource.match(/WORLD_MAP_SEA_LINE = '([^']*)'/)
  if (!seaLineMatch) throw new Error('WORLD_MAP_SEA_LINE export not found')
  const seaLine = seaLineMatch[1]
  if (!seaLine.startsWith('M')) throw new Error('nine-dash line must start with a move')
  if (seaLine.includes('Z')) throw new Error('nine-dash line must stay an open path')
  const dashCount = (seaLine.match(/M/g) || []).length
  if (dashCount !== 9) throw new Error(`nine-dash line has ${dashCount} segments, want 9`)

  const islandsMarker = 'export const WORLD_MAP_ISLANDS: readonly MapIslandMarker[] = '
  const islandsAt = tsSource.indexOf(islandsMarker)
  if (islandsAt < 0) throw new Error('WORLD_MAP_ISLANDS export not found')
  // Start after the marker: it contains "[]" in the type annotation.
  const islands = JSON.parse(sliceBalanced(tsSource, islandsAt + islandsMarker.length, '[', ']'))
  if (!Array.isArray(islands) || islands.length !== Object.keys(SCS_GROUP_LABELS).length) {
    throw new Error(`expected ${Object.keys(SCS_GROUP_LABELS).length} island markers`)
  }
  const [, , viewWidth, viewHeight] = viewBoxMatch[1].split(' ').map(Number)
  for (const island of islands) {
    if (typeof island.label !== 'string' || !island.label) throw new Error('island marker without a label')
    for (const key of ['x', 'y', 'r']) {
      if (!Number.isFinite(island[key])) throw new Error(`island marker ${island.label} has no numeric ${key}`)
    }
    if (island.x < 0 || island.x > viewWidth || island.y < 0 || island.y > viewHeight) {
      throw new Error(`island marker ${island.label} falls outside the viewBox`)
    }
  }

  return { parsed, codes, viewBox: viewBoxMatch[1], seaLine, islands }
}

async function main() {
  log(LOCAL_110M ? `reading ${LOCAL_110M}` : `downloading ${SOURCE_110M}`)
  const source110m = JSON.parse(
    LOCAL_110M ? readFileSync(LOCAL_110M, 'utf8') : await downloadWithRetry(SOURCE_110M),
  )
  if (!Array.isArray(source110m.features)) throw new Error('110m source has no features array')

  for (const feature of source110m.features) collectFeature(feature, 'ne_110m')

  const missingSupplement = SUPPLEMENT_CODES.filter(code => !countries.has(code))
  if (missingSupplement.length) {
    log(
      `110m layer omits ${missingSupplement.join(', ')}; ` +
        (LOCAL_50M ? `reading ${LOCAL_50M}` : `downloading ${SOURCE_50M}`),
    )
    const source50m = JSON.parse(
      LOCAL_50M ? readFileSync(LOCAL_50M, 'utf8') : await downloadWithRetry(SOURCE_50M),
    )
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

  log(LOCAL_10M ? `reading ${LOCAL_10M}` : `downloading ${SOURCE_10M}`)
  const source10m = JSON.parse(
    LOCAL_10M ? readFileSync(LOCAL_10M, 'utf8') : await downloadWithRetry(SOURCE_10M),
  )
  if (!Array.isArray(source10m.features)) throw new Error('10m source has no features array')

  log(
    LOCAL_CHN_MARITIME
      ? `reading ${LOCAL_CHN_MARITIME}`
      : `downloading ${SOURCE_CHN_MARITIME}`,
  )
  const maritime = JSON.parse(
    LOCAL_CHN_MARITIME
      ? readFileSync(LOCAL_CHN_MARITIME, 'utf8')
      : await downloadWithRetry(SOURCE_CHN_MARITIME),
  )
  if (!Array.isArray(maritime.features)) throw new Error('maritime indicator source has no features array')

  const { paths, viewBox, toViewBox } = buildPaths()
  const seaLine = buildSeaLine(maritime.features, toViewBox)
  const islands = collectIslandGroups(source10m.features).map(group => {
    const [x, y] = toViewBox(project(group.lon, group.lat))
    return {
      label: group.label,
      x: roundCoordinate(x),
      y: roundCoordinate(y),
      r: SCS_MARKER_RADIUS,
    }
  })
  const output = renderTypeScript(paths, seaLine, islands, viewBox)

  mkdirSync(path.dirname(OUTPUT_FILE), { recursive: true })
  writeFileSync(OUTPUT_FILE, output, 'utf8')

  const written = readFileSync(OUTPUT_FILE, 'utf8')
  const {
    parsed,
    codes,
    viewBox: verifiedViewBox,
    seaLine: verifiedSeaLine,
    islands: verifiedIslands,
  } = validateOutput(written)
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
  log(`nine-dash line: ${(verifiedSeaLine.match(/M/g) || []).length} segments`)
  log(`island markers: ${verifiedIslands.map(island => `${island.label} (${island.x}, ${island.y})`).join(', ')}`)
  log(`wrote ${path.relative(ROOT, OUTPUT_FILE)}`)

  if (bytes > 180 * 1024) throw new Error(`output is ${bytes} bytes, over the 180 KiB budget`)
  if (bytes > 150 * 1024) log(`WARNING: output is over the 150 KiB target (${(bytes / 1024).toFixed(1)} KiB)`)
  if (codes.length !== Object.keys(parsed).length) throw new Error('duplicate country codes in output')

  log('OK: all required country paths present, nine-dash line and island markers emitted, no AQ')
}

main().catch(error => {
  process.stderr.write(`[world-map] FAILED: ${error.stack || error.message}\n`)
  process.exitCode = 1
})
