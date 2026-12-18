import { describe, expect, it } from 'vite-plus/test';
import { codePoints, utf8Size } from './text.ts';

describe('codePoints', () => {
  it('counts code points as the server does, not UTF-16 units', () => {
    expect(codePoints('')).toBe(0);
    expect(codePoints('abc')).toBe(3);
    expect(codePoints('😀')).toBe(1);
    expect(codePoints('é😀x')).toBe(3);
  });
});

describe('utf8Size', () => {
  it('counts UTF-8 bytes', () => {
    expect(utf8Size('')).toBe(0);
    expect(utf8Size('abc')).toBe(3);
    expect(utf8Size('é')).toBe(2);
    expect(utf8Size('😀')).toBe(4);
  });
});
