import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import { parsePath } from './paths.ts';

const t = strings.editor.paths;

describe('parsePath', () => {
  it.each([
    ['a/b.md', 'a/b.md'],
    ['\\dir\\file.md', 'dir/file.md'],
    ['/lead/slash.md', 'lead/slash.md'],
    ['./x.md', 'x.md'],
    ['././x//y.md', 'x/y.md'],
    ['a b#?%&+ü.md', 'a b#?%&+ü.md'],
  ])('normalises %j to %j as the server does', (raw, path) => {
    expect(parsePath(raw)).toEqual({ path });
  });

  it.each([
    ['', t.empty],
    ['//', t.empty],
    ['a/./b', t.dotSegment],
    ['../x', t.dotSegment],
    ['a/..', t.dotSegment],
    ['a\0b', t.badCharacter],
    ['say "hi".md', t.badCharacter],
    ['two\nlines', t.badCharacter],
    ['cr\r.md', t.badCharacter],
    [`${'s'.repeat(101)}/x`, t.segmentTooLong],
    [Array.from({ length: 3 }, () => 'd'.repeat(90)).join('/'), t.tooLong],
  ])('refuses %j', (raw, error) => {
    expect(parsePath(raw)).toEqual({ error });
  });

  it('counts characters, not UTF-16 units', () => {
    expect(parsePath('😀'.repeat(100))).toEqual({ path: '😀'.repeat(100) });
  });
});
