// Normalizes custom event properties to the client-side limits documented for EventData.
// Kept dependency-free so it can also be unit tested in isolation.

export const MAX_STRING_LENGTH = 500;
export const MAX_PROPERTIES = 50;
export const MAX_DATA_DEPTH = 32;
export const MAX_DATA_BYTES = 8 << 10;

type DataRecord = Record<string, unknown>;

function utf8Length(value: string): number {
  let bytes = 0;
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code < 0x80) {
      bytes += 1;
    } else if (code < 0x800) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff) {
      bytes += 4;
      i++;
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

function normalizeNumber(value: number): number | null {
  if (!Number.isFinite(value)) return null;
  const rounded = Math.round(value * 10000) / 10000;
  return Number.isFinite(rounded) ? rounded : value;
}

function stringify(value: unknown): string {
  try {
    const json = JSON.stringify(value);
    return json === undefined ? String(value) : json;
  } catch {
    return String(value);
  }
}

function normalizeValue(value: unknown, ancestors: WeakSet<object>, depth: number): unknown {
  if (value === null) return null;

  switch (typeof value) {
    case 'string':
      return value.slice(0, MAX_STRING_LENGTH);
    case 'number':
      return normalizeNumber(value);
    case 'boolean':
      return value;
    case 'bigint':
      return value.toString().slice(0, MAX_STRING_LENGTH);
    case 'undefined':
    case 'function':
    case 'symbol':
      return undefined;
    default:
      break;
  }

  if (depth >= MAX_DATA_DEPTH) return '[Max depth]';

  const object = value as object;
  if (ancestors.has(object)) return '[Circular]';
  ancestors.add(object);

  try {
    if (Array.isArray(value)) {
      const items = value.map(item => {
        const normalized = normalizeValue(item, ancestors, depth + 1);
        return normalized === undefined ? null : normalized;
      });
      return stringify(items).slice(0, MAX_STRING_LENGTH);
    }

    const source = value as DataRecord;
    const result: DataRecord = {};
    let count = 0;
    for (const key of Object.keys(source)) {
      if (count >= MAX_PROPERTIES) break;
      const normalized = normalizeValue(source[key], ancestors, depth + 1);
      if (normalized === undefined) continue;
      result[key] = normalized;
      count++;
    }
    return result;
  } finally {
    ancestors.delete(object);
  }
}

/**
 * Applies the documented EventData limits and keeps the serialized object within
 * the server's 8 KB property budget. Returns undefined when the input is not a
 * plain object, so callers can omit the data field instead of sending invalid JSON.
 */
export function normalizeEventData(value: unknown): DataRecord | undefined {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return undefined;

  const normalized = normalizeValue(value, new WeakSet<object>(), 0);
  if (normalized === null || typeof normalized !== 'object' || Array.isArray(normalized)) {
    return undefined;
  }

  const source = normalized as DataRecord;
  const result: DataRecord = {};
  for (const [key, item] of Object.entries(source)) {
    if (Object.keys(result).length >= MAX_PROPERTIES) break;
    result[key] = item;
    if (utf8Length(JSON.stringify(result)) > MAX_DATA_BYTES) {
      delete result[key];
    }
  }
  return result;
}
