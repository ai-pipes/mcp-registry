import { describe, expect, it } from 'vite-plus/test';
import { audienceOptions } from '@/admin/servers/serverList.ts';
import { artifactSummary, baseline } from '../../../test/fixtures.ts';
import { filterGiven, reachOf } from './teamSkills.ts';

const ANNA = '00000000-0000-4000-8000-00000000000a';

describe('reachOf', () => {
  const pdf = baseline({ skill: 'pdf' });

  it.each([
    ['reaches', [artifactSummary({ slug: 'pdf' })]],
    ['archived', [artifactSummary({ slug: 'other' })]],
    ['archived', []],
    ['unpublished', [artifactSummary({ slug: 'pdf', version: null })]],
    ['unknown', undefined],
  ] as const)('%s', (reach, active) => {
    expect(reachOf(pdf, active && [...active])).toBe(reach);
  });
});

const rows = [
  baseline({ skill: 'all-hands' }),
  baseline({
    skill: 'deploy',
    folder: 'ops',
    mode: 'required',
    access: { kind: 'groups', groups: ['dev', 'everyone'] },
  }),
  baseline({
    skill: 'one-person',
    folder: 'ops',
    access: { kind: 'groups', groups: [], users: [ANNA] },
  }),
];
const any = { q: '', folder: '', who: '', remove: '' } as const;
const found = (f: Partial<Parameters<typeof filterGiven>[1]>) =>
  filterGiven(rows, { ...any, ...f }).map((b) => b.skill);

describe('filterGiven', () => {
  it('keeps every row in its order without a filter', () => {
    expect(found({})).toEqual(['all-hands', 'deploy', 'one-person']);
    expect(found({ q: '  ' })).toHaveLength(3);
  });

  it('searches the skill, and filters by folder', () => {
    expect(found({ q: ' DEP ' })).toEqual(['deploy']);
    expect(found({ q: 'ops' })).toEqual([]);
    expect(found({ folder: 'ops' })).toEqual(['deploy', 'one-person']);
  });

  it('keeps a group named "everyone" apart from everyone', () => {
    expect(found({ who: 'everyone' })).toEqual(['all-hands']);
    expect(found({ who: 'g:everyone' })).toEqual(['deploy']);
    expect(audienceOptions(rows).map(({ value }) => value)).toEqual([
      'everyone',
      'g:dev',
      'g:everyone',
    ]);
  });

  it('filters by whether people may remove it, together with the others', () => {
    expect(found({ remove: 'may' })).toEqual(['all-hands', 'one-person']);
    expect(found({ remove: 'cannot' })).toEqual(['deploy']);
    expect(found({ remove: 'may', folder: 'ops' })).toEqual(['one-person']);
  });
});
