import type { FolderView } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { folderView } from '../../test/fixtures.ts';
import { filterFolders, folderAudience, folderUrl } from './folderList.ts';

const ID = '00000000-0000-4000-8000-000000000001';
const seenBy = (visibility: NonNullable<FolderView['policy']>['visibility']) =>
  folderView({
    policy: { visibility, publishers: { kind: 'all' }, review: 'none' },
    // An administrator may publish everywhere, so the answer has both.
    audience: visibility.kind === 'all' ? 'everyone' : 'restricted',
  });

describe('folderAudience', () => {
  it.each([
    ['everyone, by the policy', seenBy({ kind: 'all' }), 'Seen by everyone'],
    [
      'groups by name and people as a number',
      seenBy({ kind: 'groups', groups: ['local:ops', 'developers'], users: [ID] }),
      'Seen by local:ops, developers, 1 person',
    ],
    ['only people', seenBy({ kind: 'groups', groups: [], users: [ID] }), 'Seen by 1 person'],
    ['everyone, without names', folderView({ audience: 'everyone' }), 'Seen by everyone'],
    ['some', folderView({ audience: 'restricted' }), 'Seen by some groups and people'],
    ['nothing when the server does not say', folderView(), undefined],
  ])('%s', (_name, folder, text) => {
    expect(folderAudience(folder)).toBe(text);
  });
});

describe('filterFolders', () => {
  const folders = [
    folderView({ slug: 'ops', name: 'Operations', description: 'On call' }),
    folderView({ slug: 'data', name: 'Analytics', description: 'Reports' }),
  ];
  const found = (q: string, follow: '' | 'yes' | 'no' = '') =>
    filterFolders(folders, { q, follow }, ['ops']).map((f) => f.slug);

  it('finds by the name, the slug and the description', () => {
    expect(found('')).toEqual(['ops', 'data']);
    expect(found(' ANALY ')).toEqual(['data']);
    expect(found('ops')).toEqual(['ops']);
    expect(found('call')).toEqual(['ops']);
    expect(found('nothing')).toEqual([]);
  });

  it('finds what is followed and what is not', () => {
    expect(found('', 'yes')).toEqual(['ops']);
    expect(found('', 'no')).toEqual(['data']);
    expect(found('data', 'yes')).toEqual([]);
  });
});

it('leads to the skills of a folder, of an archived one to the archived', () => {
  expect(folderUrl({ slug: 'ops', status: 'active' })).toBe('/skills?folder=ops');
  expect(folderUrl({ slug: 'ops', status: 'archived' })).toBe('/skills?folder=ops&status=archived');
});
