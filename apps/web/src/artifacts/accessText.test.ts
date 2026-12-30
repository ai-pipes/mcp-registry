import type { AccessInput } from '@mcp/contracts';
import { expect, it } from 'vite-plus/test';
import { lostBy } from './accessText.ts';

const all: AccessInput = { kind: 'all' };
const some = (groups: string[], users: string[] = []): AccessInput => ({
  kind: 'groups',
  groups,
  users,
});

it.each<[string, AccessInput, AccessInput, ReturnType<typeof lostBy>]>([
  ['everyone else', all, some(['dev']), 'others'],
  ['nobody, when all see it afterwards', some(['dev'], ['u1']), all, undefined],
  ['nobody, when all still see it', all, all, undefined],
  [
    'the groups that are only in the first',
    some(['dev', 'ops']),
    some(['qa', 'dev']),
    some(['ops']),
  ],
  [
    'the people that are only in the first',
    some(['dev'], ['u1', 'u2']),
    some(['dev'], ['u2']),
    some([], ['u1']),
  ],
  [
    'nobody, when the same are named',
    some(['a', 'b'], ['u1']),
    some(['b', 'a'], ['u1']),
    undefined,
  ],
  [
    'people of an access without a list of them',
    { kind: 'groups', groups: ['a'] },
    some(['b']),
    some(['a']),
  ],
])('a move loses %s', (_, now, after, lost) => {
  expect(lostBy(now, after)).toEqual(lost);
});
