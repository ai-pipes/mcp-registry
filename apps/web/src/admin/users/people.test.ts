import type { LocalGroup } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { userSummary } from '../../../test/fixtures.ts';
import {
  byName,
  filterPeople,
  groupOptions,
  groupsOf,
  NO_GROUP,
  personPath,
  personState,
  withAllGroups,
} from './people.ts';

const at = '2026-12-23T21:40:00Z';
const localGroup = (name: string, ...ids: string[]): LocalGroup => ({
  id: name,
  name,
  members: ids.map((id) => ({ id, name: id, kind: 'person' })),
  createdAt: at,
});

describe('personState', () => {
  it.each([
    ['active', {}],
    ['active', { directoryManaged: true, blocked: false }],
    ['refused', { accessSuspendedAt: at }],
    ['off', { disabled: true }],
    ['off', { disabled: true, accessSuspendedAt: at }],
    ['offByProvider', { disabled: true, directoryManaged: true, accessSuspendedAt: at }],
    ['blocked', { disabled: true, directoryManaged: true, blocked: true, accessSuspendedAt: at }],
    // A block counts only while the provider manages the person.
    ['active', { directoryManaged: false, blocked: true }],
    ['off', { directoryManaged: false, blocked: true, disabled: true }],
  ] as const)('is %s for %o', (state, overrides) => {
    expect(personState(userSummary(overrides))).toBe(state);
  });
});

describe('groupsOf', () => {
  it('keeps the groups of a sign-in apart from those of the gateway', () => {
    const local = [localGroup('local:dev', 'u2'), localGroup('local:ops', 'u1', 'u2')];
    expect(groupsOf(userSummary({ groups: ['mcp-users'] }), local)).toEqual({
      own: ['mcp-users'],
      local: ['local:ops'],
    });
  });
});

describe('personPath', () => {
  it('leads to the page of a person or of a service account', () => {
    expect(personPath({ id: 'u1', kind: 'person' })).toBe('/admin/users/u1');
    expect(personPath({ id: 'a/b', kind: 'service' })).toBe('/admin/service-accounts/a%2Fb');
  });
});

const PEOPLE = withAllGroups(
  [
    userSummary({
      id: 'anna',
      name: 'Anna Berg',
      email: 'anna@example.com',
      sub: 'idp|77',
      role: 'admin',
      groups: ['developers'],
    }),
    userSummary({ id: 'boris', name: 'Boris', sub: 'boris', directoryManaged: true }),
    userSummary({ id: 'clara', name: 'Clara', sub: 'clara', disabled: true }),
  ],
  [localGroup('local:ops', 'boris')],
);
const any = { q: '', state: '', role: '', group: '', managed: '' };

describe('byName', () => {
  it('puts people in the order of their names in any case, namesakes by email or sub', () => {
    const rows = [
      userSummary({ name: 'viktor', email: 'v@example.com' }),
      userSummary({ name: 'Élodie', email: 'e@example.com' }),
      userSummary({ name: 'Ben', email: null, sub: 'ben-2' }),
      userSummary({ name: 'Ben', email: 'z@example.com', sub: 'ben-0' }),
      userSummary({ name: 'Ben', email: null, sub: 'ben-1' }),
      userSummary({ name: 'Ben', email: 'a@example.com', sub: 'ben-9' }),
      userSummary({ name: 'aisha', email: 'x@example.com' }),
    ];
    expect(rows.toSorted(byName).map(({ name, email, sub }) => `${name} ${email ?? sub}`)).toEqual([
      'aisha x@example.com',
      'Ben a@example.com',
      'Ben ben-1',
      'Ben ben-2',
      'Ben z@example.com',
      'Élodie e@example.com',
      'viktor v@example.com',
    ]);
  });
});

describe('filterPeople', () => {
  it.each([
    [{}, ['anna', 'boris', 'clara']],
    [{ q: ' BERG ' }, ['anna']],
    [{ q: 'anna@' }, ['anna']],
    [{ q: 'IDP|77' }, ['anna']],
    [{ q: 'null' }, []],
    [{ state: 'off' }, ['clara']],
    [{ state: 'active', role: 'member' }, ['boris']],
    [{ role: 'admin' }, ['anna']],
    [{ group: 'developers' }, ['anna']],
    [{ group: 'local:ops' }, ['boris']],
    [{ group: NO_GROUP }, ['clara']],
    [{ managed: 'provider' }, ['boris']],
    [{ managed: 'gateway' }, ['anna', 'clara']],
  ])('%o', (filter, ids) => {
    expect(filterPeople(PEOPLE, { ...any, ...filter }).map(({ id }) => id)).toEqual(ids);
  });
});

describe('groupOptions', () => {
  it('has "No group", then each group once, by name', () => {
    const twice = [...PEOPLE, userSummary({ groups: ['analytics', 'developers'] })];
    expect(groupOptions(twice).map(({ label }) => label)).toEqual([
      'No group',
      'analytics',
      'developers',
      'local:ops',
    ]);
  });
});
