import type { AccessInput, AccessReason } from '@mcp/contracts';
import { expect, it } from 'vite-plus/test';
import { lostBy, reasonsText } from './accessText.ts';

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

const group = (name: string): AccessReason => ({ kind: 'group', group: name });

it.each<[AccessReason[], string]>([
  [[], ''],
  [[group('developers')], 'Through the group developers.'],
  [[group('developers'), group('platform')], 'Through the groups developers, platform.'],
  [
    [group('developers'), { kind: 'named' }, group('platform')],
    'By name, through the groups developers, platform.',
  ],
])('the reasons are one sentence, the groups together and last', (reasons, text) => {
  const texts = { admin: 'as an administrator', everyone: 'as everyone', named: 'by name' };
  expect(reasonsText(reasons, texts)).toBe(text);
});
