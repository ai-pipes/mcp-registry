import { describe, expect, it } from 'vite-plus/test';
import { parseDecimal, parseVersionParam } from './versionParam.ts';

describe('parseVersionParam', () => {
  it('is undefined without a parameter', () => {
    expect(parseVersionParam(null)).toBeUndefined();
  });

  it('reads a decimal version from 1 to 2147483647', () => {
    expect(parseVersionParam('1')).toBe(1);
    expect(parseVersionParam('42')).toBe(42);
    expect(parseVersionParam('2147483647')).toBe(2147483647);
  });

  it.each(['', '0', '-1', '1.5', '1e3', 'abc', ' 1', '1 ', '01', '+1', '0x10', '2147483648'])(
    'refuses %j',
    (raw) => {
      expect(parseVersionParam(raw)).toBe('invalid');
    },
  );
});

describe('parseDecimal', () => {
  it('reads a decimal from 0 to 2147483647', () => {
    expect(parseDecimal('0')).toBe(0);
    expect(parseDecimal('7')).toBe(7);
    expect(parseDecimal('2147483647')).toBe(2147483647);
  });

  it.each([null, '', '-1', '01', '+1', '1.5', '2147483648', 'pending'])('refuses %j', (raw) => {
    expect(parseDecimal(raw)).toBeUndefined();
  });
});
