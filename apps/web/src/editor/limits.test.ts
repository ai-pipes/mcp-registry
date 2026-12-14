import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import type { DraftFile } from './draft.ts';
import { checkLimits } from './limits.ts';

const kept = (path: string, size: number): DraftFile => ({ path, kind: 'kept', size });
const many = (n: number, size: number) =>
  Array.from({ length: n }, (_, i) => kept(`f${i}.bin`, size));
const t = strings.editor.limits;

describe('checkLimits', () => {
  it.each([
    ['a file over 1 MiB', 'skill', [kept('big.bin', 1_048_577)], t.file('big.bin')],
    ['10 MiB + 1 byte over 11 files', 'skill', [...many(10, 1_048_576), kept('x', 1)], t.total],
    ['501 files', 'skill', many(501, 1), t.count],
    ['SUBAGENT.md of 65 537 bytes', 'subagent', [kept('SUBAGENT.md', 65_537)], t.subagent],
  ] as const)('refuses %s', (_, kind, files, message) => {
    expect(checkLimits([...files], kind)).toBe(message);
  });

  it.each([
    ['a file of exactly 1 MiB', 'skill', [kept('big.bin', 1_048_576)]],
    ['exactly 10 MiB', 'skill', many(10, 1_048_576)],
    ['500 files', 'skill', many(500, 1)],
    ['SUBAGENT.md of 65 536 bytes', 'subagent', [kept('SUBAGENT.md', 65_536)]],
    ['a big SUBAGENT.md in a skill', 'skill', [kept('SUBAGENT.md', 65_537)]],
  ] as const)('accepts %s', (_, kind, files) => {
    expect(checkLimits([...files], kind)).toBeNull();
  });

  it('counts UTF-8 bytes of text, not characters', () => {
    // 'ё' is two bytes: 524 289 characters are 1 048 578 bytes.
    const body = 'ё'.repeat(524_289);
    const file: DraftFile = { path: 'ru.md', kind: 'text', text: body, size: 0 };
    expect(checkLimits([file], 'skill')).toBe(t.file('ru.md'));
    const prompt: DraftFile = {
      path: 'SUBAGENT.md',
      kind: 'text',
      text: 'ё'.repeat(32_769),
      size: 0,
    };
    expect(checkLimits([prompt], 'subagent')).toBe(t.subagent);
  });

  it('an upload counts its File size', () => {
    const file = new File([new Uint8Array(1_048_577)], 'big.bin');
    expect(checkLimits([{ path: 'big.bin', kind: 'upload', file, size: 0 }], 'skill')).toBe(
      t.file('big.bin'),
    );
  });
});
