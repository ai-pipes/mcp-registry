import { describe, expect, it } from 'vite-plus/test';
import { splitHidden, visibleText } from './hiddenText.ts';

const tags = (text: string) =>
  Array.from(text, (c) => String.fromCodePoint(0xe0000 + (c.codePointAt(0) ?? 0))).join('');

describe('splitHidden', () => {
  it.each([
    ['a bidirectional override', 'a\u202Eb', ['a', { hidden: 'U+202E' }, 'b']],
    ['a run', '\u200B\u200Cx', [{ hidden: 'U+200B U+200C' }, 'x']],
    ['a control', 'a\x1B[0m', ['a', { hidden: 'U+001B' }, '[0m']],
    ['a carriage return inside a line', 'a\rb', ['a', { hidden: 'U+000D' }, 'b']],
    ['a byte order mark inside', 'a\uFEFFb', ['a', { hidden: 'U+FEFF' }, 'b']],
    ['a joiner between letters', 'a\u200Db', ['a', { hidden: 'U+200D' }, 'b']],
    ['a joiner after an emoji only', '\u{1F468}\u200Db', ['\u{1F468}', { hidden: 'U+200D' }, 'b']],
    ['a selector after a letter', 'a\uFE0F', ['a', { hidden: 'U+FE0F' }]],
    ['tags', `a${tags('hi')}`, ['a', { hidden: 'U+E0068 U+E0069' }]],
    [
      'a long run, cut',
      tags('ignore it all'),
      [
        {
          hidden: 'U+E0069 U+E0067 U+E006E U+E006F U+E0072 U+E0065 U+E0020 U+E0069 … ×13',
        },
      ],
    ],
  ])('shows %s', (_name, text, parts) => {
    expect(splitHidden(text)).toEqual(parts);
  });

  it.each([
    ['plain text', 'a\tb\r\nc'],
    ['a line of a CRLF file', 'a\r'],
    ['a leading byte order mark', '\uFEFF# A'],
    ['a family emoji', '\u{1F468}\u200D\u{1F469}\u200D\u{1F467}'],
    ['emoji with selectors', '\u2764\uFE0F\u200D\u{1F525} 1\uFE0F\u20E3'],
    ['skin tones', '\u{1F9D1}\u{1F3FD}\u200D\u{1F4BB}'],
    ['the flag of Wales', `\u{1F3F4}${tags('gbwls')}\u{E007F}`],
    ['Persian', '\u0645\u06CC\u200C\u062E\u0648\u0627\u0647\u0645'],
    ['Hindi', '\u0915\u094D\u200D\u0937'],
    ['Thai', '\u0E44\u0E17\u0E22\u200B\u0E44\u0E17\u0E22'],
    ['an ideographic variant', '\u845B\u{E0100}'],
  ])('leaves %s alone', (_name, text) => {
    expect(splitHidden(text)).toEqual([text]);
  });

  it('is empty for an empty text', () => {
    expect(splitHidden('')).toEqual([]);
  });

  it('a flood of hidden characters does not become a flood of marks', () => {
    const parts = splitHidden('a\u200B'.repeat(50_000));
    expect(parts.length).toBeLessThan(5000);
    expect(parts.at(-1)).toMatch(/^.*a\[U\+200B\]$/);
    expect(parts.filter((p) => typeof p === 'string' && p.includes('\u200B'))).toEqual([]);
  });
});

describe('visibleText', () => {
  it('names the hidden characters in a text that can hold no elements', () => {
    expect(visibleText('Ji\u200Bra')).toBe('JiU+200Bra');
    expect(visibleText('Jira')).toBe('Jira');
  });
});
