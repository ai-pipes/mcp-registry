import type { LocalGroup, UserSummary } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { serverView, userSummary } from '../../../test/fixtures.ts';
import { filterGroups, groupRows } from './groupRows.ts';

const person = (id: string, groups: string[], overrides: Partial<UserSummary> = {}) =>
  userSummary({ id, name: id, groups, ...overrides });
const bot = (id: string, groups: string[]) => person(id, groups, { kind: 'service' });
const local = (name: string, ...ids: string[]): LocalGroup => ({
  id: `id-${name}`,
  name,
  members: ids.map((id) => ({ id, name: id, kind: 'person' })),
  createdAt: '2026-12-01T10:00:00Z',
});
const open = (slug: string, ...groups: string[]) =>
  serverView({ slug, access: { kind: 'groups', groups, users: ['anna'] } });

/** Each row in short: its name, its keeper, the ids of its members and the slugs of its servers. */
const short = (...from: Parameters<typeof groupRows>) =>
  groupRows(...from).map(({ name, keeper, members, servers }) => [
    name,
    keeper,
    members.map(({ id }) => id),
    servers.map(({ slug }) => slug),
  ]);

describe('groupRows', () => {
  it('has the groups of people, by name, with whoever has them', () => {
    expect(short([person('anna', ['ops', 'dev']), person('boris', ['dev'])], [], [])).toEqual([
      ['dev', 'provider', ['anna', 'boris'], []],
      ['ops', 'provider', ['anna'], []],
    ]);
  });

  it('tells a group that only service accounts have from one that a person has too', () => {
    const users = [bot('ci', ['bots', 'dev']), person('anna', ['dev']), bot('cd', ['bots'])];
    expect(short(users, [], [])).toEqual([
      ['bots', 'accounts', ['ci', 'cd'], []],
      ['dev', 'provider', ['ci', 'anna'], []],
    ]);
  });

  it('has the groups of the gateway, also an empty one, with their ids', () => {
    const rows = [local('local:ops', 'anna'), local('local:empty')];
    expect(short([person('anna', [])], rows, [])).toEqual([
      ['local:empty', 'gateway', [], []],
      ['local:ops', 'gateway', ['anna'], []],
    ]);
    expect(groupRows([], rows, []).map(({ id }) => id)).toEqual(['id-local:empty', 'id-local:ops']);
    expect(groupRows([person('anna', ['dev'])], [], [])[0]?.id).toBeUndefined();
  });

  it('takes the members of a group of the gateway from the gateway alone', () => {
    const rows = [local('local:ops', 'anna')];
    expect(short([person('boris', ['local:ops'])], rows, [])).toEqual([
      ['local:ops', 'gateway', ['anna'], []],
    ]);
  });

  it('counts whoever is turned off', () => {
    expect(short([person('anna', ['dev'], { disabled: true })], [], [])).toEqual([
      ['dev', 'provider', ['anna'], []],
    ]);
  });

  it('counts someone once whose group is given twice', () => {
    expect(short([person('anna', ['dev', 'dev'])], [], [])).toEqual([
      ['dev', 'provider', ['anna'], []],
    ]);
  });

  it('has the servers whose access names the group, not those open to everyone', () => {
    const servers = [
      open('gitea', 'dev', 'local:ops'),
      serverView({ slug: 'wiki' }),
      open('grafana', 'local:ops', 'nobody-has-it'),
    ];
    expect(short([person('anna', ['dev'])], [local('local:ops')], servers)).toEqual([
      ['dev', 'provider', ['anna'], ['gitea']],
      ['local:ops', 'gateway', [], ['gitea', 'grafana']],
    ]);
  });
});

describe('filterGroups', () => {
  const rows = groupRows(
    [person('anna', ['Developers']), bot('ci', ['bots'])],
    [local('local:dev')],
    [],
  );
  it.each([
    [{ q: '', kept: '' }, ['bots', 'Developers', 'local:dev']],
    [{ q: ' DEV ', kept: '' }, ['Developers', 'local:dev']],
    [{ q: 'dev', kept: 'gateway' }, ['local:dev']],
    [{ q: '', kept: 'provider' }, ['Developers']],
    [{ q: '', kept: 'accounts' }, ['bots']],
  ])('%o', (filter, names) => {
    expect(filterGroups(rows, filter).map(({ name }) => name)).toEqual(names);
  });
});
