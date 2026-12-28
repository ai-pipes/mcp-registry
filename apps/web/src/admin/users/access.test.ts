import type { AccessReason, PersonServers } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { whyText } from './access.ts';

type PersonServer = PersonServers[number];

const ID = '00000000-0000-4000-8000-00000000000a';
const OTHER = '00000000-0000-4000-8000-00000000000b';
const server = (overrides: Partial<PersonServer>): PersonServer => ({
  slug: 'jira',
  name: 'Jira',
  status: 'active',
  access: { kind: 'groups', groups: ['developers'] },
  allowed: false,
  reasons: [],
  tools: 0,
  toolCount: 5,
  ...overrides,
});
const person = { managed: false, id: ID, local: [] as string[] };
const group = (name: string): AccessReason => ({ kind: 'group', group: name });
const allowedFor = (reasons: AccessReason[]) => whyText(server({ allowed: true, reasons }), person);

describe('whyText, for who may use the server', () => {
  it.each([
    ['Administrators may use every server', [{ kind: 'admin' }]],
    ['Administrators may use every server', [{ kind: 'admin' }, group('developers')]],
    ['Open to everyone', [{ kind: 'everyone' }]],
    ['Through group developers', [group('developers')]],
    ['Through group developers, group local:ops', [group('developers'), group('local:ops')]],
    ['Named in its access', [{ kind: 'named' }]],
    ['Through group developers, named in its access', [group('developers'), { kind: 'named' }]],
    ['Through group developers, named in its access', [{ kind: 'named' }, group('developers')]],
  ] satisfies [string, AccessReason[]][])('%s', (text, reasons) => {
    expect(allowedFor(reasons)).toBe(text);
  });

  it('a reason this page does not know breaks nothing and claims nothing', () => {
    const unknown: AccessReason = JSON.parse('{"kind":"moonlight"}');
    expect(allowedFor([unknown])).toBe('Its access lets them in');
    expect(allowedFor([unknown, group('developers')])).toBe('Through group developers');
  });
});

describe('whyText, for who may not', () => {
  it('a server that is off is only that, whatever its access says', () => {
    const off = server({ status: 'disabled', reasons: [{ kind: 'admin' }] });
    expect(whyText(off, person)).toBe('The server is turned off');
  });

  it.each([
    ['Not in a', ['a']],
    ['Not in a or b', ['a', 'b']],
    ['Not in a, b or c', ['a', 'b', 'c']],
    ['Not in a, b or 2 more', ['a', 'b', 'c', 'd']],
  ])('%s', (text, groups) => {
    expect(whyText(server({ access: { kind: 'groups', groups } }), person)).toBe(text);
  });

  // The server always sends one with such an access: the page adds none of its own.
  it('no reason for a server that is open to everyone', () => {
    expect(whyText(server({ access: { kind: 'all' } }), person)).toBe('The server gave no reason');
  });

  it('a server for named people only', () => {
    const access: PersonServer['access'] = { kind: 'groups', groups: [], users: [OTHER] };
    expect(whyText(server({ access }), person)).toBe('Not named in its access');
    expect(whyText(server({ access }), { ...person, managed: true })).toBe(
      'Not named in its access',
    );
  });

  // Added to the group after the server had answered.
  it('never speaks of the provider for a person it does not manage', () => {
    const access: PersonServer['access'] = { kind: 'groups', groups: ['local:ops'] };
    const added = { ...person, local: ['local:ops'] };
    expect(whyText(server({ access }), added)).toBe('Not in local:ops');
  });

  describe('whom the identity provider manages', () => {
    const PROVIDER_ONLY = 'Only groups from the identity provider count for this person';
    const managed = { managed: true, id: ID, local: ['local:ops'] };

    it('is named, or in a group of the gateway that is', () => {
      const named: PersonServer['access'] = { kind: 'groups', groups: ['developers'], users: [ID] };
      const byGroup: PersonServer['access'] = { kind: 'groups', groups: ['local:ops'] };
      expect(whyText(server({ access: named }), managed)).toBe(PROVIDER_ONLY);
      expect(whyText(server({ access: byGroup }), managed)).toBe(PROVIDER_ONLY);
    });

    it('is neither', () => {
      const access: PersonServer['access'] = {
        kind: 'groups',
        groups: ['developers', 'local:qa'],
        users: [OTHER],
      };
      expect(whyText(server({ access }), managed)).toBe('Not in developers or local:qa');
    });
  });
});
