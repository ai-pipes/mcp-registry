import { AuditQuery } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { strings } from '../../strings.ts';
import { actionQuery, CHANGE_ACTIONS, GROUPS, WHAT } from './actions.ts';

const all = Object.values(GROUPS).flat();

describe('the actions', () => {
  it('that have words are each in one group', () => {
    expect(all.toSorted()).toEqual(Object.keys(strings.audit.actions).toSorted());
  });

  it('the last changes leave out are not taken for changes here either', () => {
    const { servers, people, skills, keys } = GROUPS;
    const rest = [...servers, ...people, ...skills, ...keys].filter(
      (code) => !CHANGE_ACTIONS.includes(code),
    );
    expect(rest).toEqual([
      'user.rekey',
      'user.groups_changed',
      'user.profile_changed',
      'user.directory_linked',
      'user.directory_unlinked',
      'scim.change_refused',
      'artifact.submit',
      'secrets.key_check_reset',
      'audit.chain_started',
      'audit.chain_segment',
      'audit.pruned',
      'audit.sink_failing',
      'audit.sink_recovered',
      'audit.verified',
    ]);
    expect(CHANGE_ACTIONS).toHaveLength(45);
    expect(new Set(CHANGE_ACTIONS).size).toBe(45);
    expect(CHANGE_ACTIONS.filter((code) => !all.includes(code))).toEqual([]);
  });

  it.each(['changes', ...Object.keys(GROUPS)])(
    '%s asks for no more actions than the server takes',
    (value) => {
      expect(AuditQuery.safeParse(actionQuery(value)).error).toBeUndefined();
    },
  );
});

describe('what is asked of the server', () => {
  it.each([
    ['', {}],
    ['changes', { actions: CHANGE_ACTIONS.join(',') }],
    [
      'signIns',
      {
        actions:
          'auth.login,auth.login_failed,auth.logout,auth.logout_all,auth.link_issued,auth.token_ip_locked,scim.token_ip_locked',
      },
    ],
    ['server.create', { action: 'server.create' }],
    // A newer server may know more.
    ['server.renamed', { action: 'server.renamed' }],
    ['nonsense', {}],
    ['constructor', {}],
    [`a.${'x'.repeat(99)}`, {}],
  ])('%s', (value, query) => {
    expect(actionQuery(value)).toEqual(query);
  });
});

describe('the choices of "What"', () => {
  it('are all changes, the groups, then the actions under the names of the groups', () => {
    const groups = Object.values(strings.audit.groups);
    expect(WHAT.slice(0, 7).map(({ label, group }) => [label, group])).toEqual(
      ['All changes', ...groups].map((label) => [label, undefined]),
    );
    expect(WHAT.slice(7).map(({ value }) => value)).toEqual(all);
    expect([...new Set(WHAT.slice(7).map(({ group }) => group))]).toEqual(groups);
  });

  it('do not promise less than an action stands for', () => {
    const labels = new Map(WHAT.map(({ value, label }) => [value, label]));
    expect(labels.get('server.sync')).toBe('Updated or checked the tools of a server');
    expect(labels.get('user.enable')).toBe('Account enabled by the identity provider');
    expect(labels.get('user.disable')).toBe('Disabled or enabled an account');
  });

  it('have words of their own, and the actions are found by the code too', () => {
    expect(new Set(WHAT.map(({ label }) => label)).size).toBe(WHAT.length);
    for (const { value, label, keywords } of WHAT.slice(7)) {
      expect(label).toMatch(/^[A-Z][^.{}]+$/);
      expect(keywords).toBe(value);
    }
  });
});
