import type { SkillSetChoices } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { skillSetEntry } from '../../test/fixtures.ts';
import { reasonsOf, removable, removedByMe } from './reasons.ts';

const ops = { slug: 'ops', name: 'Ops' };
const chose = (choices: Partial<SkillSetChoices> = {}): SkillSetChoices => ({
  skills: [],
  folders: [],
  hidden: [],
  ...choices,
});
const plain = skillSetEntry({ slug: 'lint', folder: ops });
const required = skillSetEntry({ slug: 'lint', folder: ops, required: true });

describe('reasonsOf', () => {
  it.each([
    ['required', required, chose(), ['required']],
    ['given', plain, chose(), ['given']],
    ['added', plain, chose({ skills: ['lint'] }), ['added']],
    ['folder', plain, chose({ folders: ['ops'] }), ['folder']],
    [
      'the strongest first',
      required,
      chose({ skills: ['lint'], folders: ['ops'] }),
      ['required', 'folder', 'added'],
    ],
    [
      'the folder before the own choice',
      plain,
      chose({ skills: ['lint'], folders: ['ops'] }),
      ['folder', 'added'],
    ],
    [
      'nothing of another skill or folder',
      plain,
      chose({ skills: ['x'], folders: ['y'] }),
      ['given'],
    ],
  ])('%s', (_name, entry, choices, reasons) => {
    expect(reasonsOf(entry, choices)).toEqual(reasons);
  });
});

it('only what is required or comes with a folder cannot be removed', () => {
  expect(removable(['given'])).toBe(true);
  expect(removable(['added'])).toBe(true);
  expect(removable(['required'])).toBe(false);
  expect(removable(['folder', 'added'])).toBe(false);
  expect(removable(['required', 'added'])).toBe(false);
});

it('what was removed but still comes with a folder is not among the removed', () => {
  const choices = chose({ folders: ['ops'], hidden: ['lint', 'old'] });
  expect(removedByMe([plain], choices)).toEqual(['old']);
  expect(removedByMe([], choices)).toEqual(['lint', 'old']);
});
