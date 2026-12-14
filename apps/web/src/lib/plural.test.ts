import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import { plural } from './plural.ts';

const files = { one: 'file', other: 'files' };

describe('plural', () => {
  it.each([
    [0, 'files'],
    [1, 'file'],
    [2, 'files'],
    [5, 'files'],
    [11, 'files'],
    [21, 'files'],
    [101, 'files'],
    [1.5, 'files'],
  ])('%d → %s', (n, form) => {
    expect(plural(n, files)).toBe(form);
  });

  it('agrees the count strings', () => {
    expect(strings.diff.unchangedFiles(1)).toBe('1 unchanged file');
    expect(strings.diff.unchangedFiles(3)).toBe('3 unchanged files');
  });
});
