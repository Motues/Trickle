import { describe, expect, it } from 'vitest';
import {
  MAX_DATA_BYTES,
  MAX_DATA_DEPTH,
  MAX_PROPERTIES,
  MAX_STRING_LENGTH,
  normalizeEventData,
} from '../src/data';

describe('normalizeEventData', () => {
  it('returns undefined for non-object values', () => {
    expect(normalizeEventData(undefined)).toBeUndefined();
    expect(normalizeEventData(null)).toBeUndefined();
    expect(normalizeEventData('text')).toBeUndefined();
    expect(normalizeEventData([1, 2])).toBeUndefined();
  });

  it('truncates strings and rounds numbers to four decimal places', () => {
    const result = normalizeEventData({
      long: 'a'.repeat(MAX_STRING_LENGTH + 100),
      pi: 3.14159265,
      negative: -1.23456,
      notANumber: Number.NaN,
    })!;
    expect(String(result.long)).toHaveLength(MAX_STRING_LENGTH);
    expect(result.pi).toBe(3.1416);
    expect(result.negative).toBe(-1.2346);
    expect(result.notANumber).toBeNull();
  });

  it('serializes arrays to a bounded JSON string', () => {
    const result = normalizeEventData({ tags: ['a', 1, { b: 2.34567 }] })!;
    expect(typeof result.tags).toBe('string');
    expect(JSON.parse(String(result.tags))).toEqual(['a', 1, { b: 2.3457 }]);
  });

  it('keeps at most 50 properties on each object', () => {
    const input: Record<string, number> = {};
    for (let i = 0; i < MAX_PROPERTIES + 10; i++) input['k' + i] = i;
    const result = normalizeEventData(input)!;
    expect(Object.keys(result)).toHaveLength(MAX_PROPERTIES);
    expect(result.k0).toBe(0);
    expect(result.k50).toBeUndefined();
  });

  it('caps nesting depth and handles circular references without throwing', () => {
    let deep: Record<string, unknown> = { leaf: 'value' };
    for (let i = 0; i < MAX_DATA_DEPTH + 5; i++) deep = { child: deep };
    const deepResult = normalizeEventData(deep)!;
    let node: any = deepResult;
    for (let i = 0; i < MAX_DATA_DEPTH; i++) node = node.child;
    expect(node).toBe('[Max depth]');

    const circular: Record<string, unknown> = { ok: true };
    circular.self = circular;
    expect(normalizeEventData(circular)!.self).toBe('[Circular]');
  });

  it('keeps serialized data within the 8 KB server budget', () => {
    const input: Record<string, string> = {};
    for (let i = 0; i < 50; i++) input['key' + i] = '数'.repeat(500);
    const result = normalizeEventData(input)!;
    const serialized = JSON.stringify(result);
    expect(Buffer.byteLength(serialized, 'utf8')).toBeLessThanOrEqual(MAX_DATA_BYTES);
    expect(Object.keys(result).length).toBeLessThan(50);
    expect(Object.keys(result)[0]).toBe('key0');
  });
});
