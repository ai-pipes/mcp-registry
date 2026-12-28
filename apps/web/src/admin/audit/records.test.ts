import type { AuditEntry } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { auditEntry } from '../../../test/fixtures.ts';
import { GROUPS } from './actions.ts';
import { actorOf, peopleOf, recordText } from './records.ts';

const ANNA = '00000000-0000-4000-8000-000000000001';
const GONE = '00000000-0000-4000-8000-000000000002';
const GROUP = '00000000-0000-4000-8000-000000000003';
const names = {
  servers: new Map([['gitlab', 'GitLab']]),
  people: new Map([[ANNA, 'Anna Petrova']]),
};
const told = (action: string, over: Partial<AuditEntry> = {}) => {
  const { what, target } = recordText(auditEntry({ action, ...over }), names);
  return [what, target];
};

const who = (over: Partial<AuditEntry>, gone = false) =>
  actorOf(auditEntry(over), names.people, gone);

describe('recordText', () => {
  // The records as the server writes them: action, target, meta.
  it.each<[string, string | null, AuditEntry['meta'], string, string | null]>([
    ['server.create', 'gitlab', { auth: 'none' }, 'Added a server', 'GitLab'],
    ['server.create', 'jira', { auth: 'none' }, 'Added a server', 'jira'],
    ['server.status', 'gitlab', { status: 'active' }, 'Turned on a server', 'GitLab'],
    ['server.status', 'gitlab', { status: 'disabled' }, 'Turned off a server', 'GitLab'],
    [
      'server.new_tools',
      'gitlab',
      { from: 'show', to: 'hide' },
      'New tools of a server now start hidden',
      'GitLab',
    ],
    [
      'server.new_tools',
      'gitlab',
      { from: 'hide', to: 'show' },
      'New tools of a server are now shown at once',
      'GitLab',
    ],
    [
      'server.sync',
      'gitlab',
      { added: 2, changed: 1, removed: 0, via: 'scheduler', tools: {} },
      'Tools updated: 2 added, 1 changed',
      'GitLab',
    ],
    [
      'server.sync',
      'gitlab',
      { added: 0, changed: 0, removed: 1200 },
      'Tools updated: 1,200 removed',
      'GitLab',
    ],
    [
      'server.sync',
      'gitlab',
      { added: 0, changed: 0, removed: 0, protocol: { from: 'a', to: 'b' } },
      'Tools checked, none changed',
      'GitLab',
    ],
    ['server.sync', 'gitlab', { error: 'timeout' }, 'Tools could not be updated', 'GitLab'],
    // Fields that are missing or of another type say nothing.
    ['server.sync', 'gitlab', {}, 'Tools updated', 'GitLab'],
    ['server.sync', 'gitlab', { added: 2, changed: '1', removed: 0 }, 'Tools updated', 'GitLab'],
    ['tool.hide', 'gitlab.list.issues', {}, 'Hid a tool', 'list.issues (GitLab)'],
    [
      'tool.access',
      'gitlab.search',
      { from: null, to: { kind: 'groups', groups: ['ops'] } },
      'Changed who can use a tool',
      'search (GitLab)',
    ],
    [
      'tool.access',
      'gitlab.search',
      { from: { kind: 'groups', groups: [] }, to: null },
      'Let everyone who can use its server use a tool',
      'search (GitLab)',
    ],
    ['user.create', ANNA, { sub: 'anna', via: 'scim' }, 'Added a person', 'Anna Petrova'],
    [
      'user.create',
      ANNA,
      { sub: 'anna', via: 'oidc' },
      'Signed in for the first time',
      'Anna Petrova',
    ],
    ['user.provision', ANNA, { via: 'cli', created: true }, 'Added a person', 'Anna Petrova'],
    ['user.provision', ANNA, { via: 'cli', created: false }, 'Updated a person', 'Anna Petrova'],
    ['user.disable', ANNA, { disabled: true }, 'Disabled an account', 'Anna Petrova'],
    ['user.disable', ANNA, { via: 'scim' }, 'Disabled an account', 'Anna Petrova'],
    ['user.disable', ANNA, { disabled: false }, 'Enabled an account', 'Anna Petrova'],
    [
      'user.role_changed',
      ANNA,
      { from: 'member', to: 'admin' },
      'Role changed to administrator',
      'Anna Petrova',
    ],
    ['auth.access_suspended', ANNA, { reason: 'scim' }, 'Suspended access', 'Anna Petrova'],
    ['group.create', GROUP, { name: 'local:ops' }, 'Created a group', 'local:ops'],
    [
      'group.members',
      GROUP,
      { name: 'local:ops', added: [ANNA], removed: [] },
      'Changed the members of a group',
      'local:ops',
    ],
    [
      'group.members',
      GROUP,
      { name: 'local:ops', added: [], removed: [] },
      'Saved the members of a group, none changed',
      'local:ops',
    ],
    [
      'group.members',
      GROUP,
      { name: 'local:ops', added: [] },
      'Changed the members of a group',
      'local:ops',
    ],
    ['folder.import', 'ops', { from: 'skills-registry' }, 'Imported a folder', 'ops'],
    ['folder.policy_set', 'platform', {}, 'Set the access rules of a folder', 'platform'],
    ['artifact.create', 'subagent/qa', { version: 1 }, 'Created a subagent', 'qa'],
    [
      'artifact.create',
      'skill/pdf',
      { versionId: GROUP },
      'Submitted a new skill for review',
      'pdf',
    ],
    [
      'artifact.restore',
      'skill/pdf',
      { version: 4 },
      'Restored an earlier version of a skill',
      'pdf',
    ],
    [
      'artifact.restore',
      'skill/pdf',
      { versionId: GROUP },
      'Submitted an earlier version of a skill for review',
      'pdf',
    ],
    ['artifact.create', 'skill/pdf', {}, 'Created a skill', 'pdf'],
    ['artifact.restore', 'skill/pdf', {}, 'Restored an earlier version of a skill', 'pdf'],
    [
      'artifact.reject',
      'subagent/qa',
      { versionId: GROUP },
      'Closed an unpublished change of a subagent',
      'qa',
    ],
    [
      'artifact.import',
      'skill/pdf',
      { versions: 3, from: 'skills-registry' },
      'Imported a skill',
      'pdf',
    ],
    ['skillset.baseline_set', 'release-notes', {}, 'Changed who is given a skill', 'release-notes'],
    [
      'skillset.baseline_remove',
      'release-notes',
      {},
      'Stopped giving out a skill',
      'release-notes',
    ],
    ['artifact.move', 'skill/pdf', { folder: 'ops' }, 'Moved a skill to another folder', 'pdf'],
    [
      'secrets.rotate',
      null,
      { servers: { resealed: 3, failed: 0 }, connections: { resealed: 9, failed: 0 } },
      'Rotated the encryption key',
      null,
    ],
    [
      'secrets.rotate',
      null,
      { servers: { resealed: 3, failed: 0 }, connections: { resealed: 9, failed: 1 } },
      'Rotated the encryption key, but not for every secret',
      null,
    ],
    [
      'secrets.rotate',
      null,
      {
        servers: { resealed: 3, failed: 0 },
        connections: { resealed: 0, failed: 0 },
        keyCheck: 'unreadable',
      },
      'Rotated the encryption key, but not for every secret',
      null,
    ],
    [
      'secrets.rotate',
      null,
      {
        servers: { resealed: 0, failed: 2 },
        connections: { resealed: 0, failed: 0 },
        keyCheck: 'absent',
      },
      'Tried to rotate the encryption key',
      null,
    ],
    [
      'secrets.rotate',
      null,
      {
        servers: { resealed: 0, failed: 2 },
        connections: { resealed: 0, failed: 0 },
        keyCheck: 'resealed',
      },
      'Rotated the encryption key, but not for every secret',
      null,
    ],
    ['scim.token_create', GROUP, { name: 'okta' }, 'Created a SCIM token', 'okta'],
    [
      'scim.change_refused',
      ANNA,
      { reason: 'last_admin' },
      'Change by the identity provider refused',
      'Anna Petrova',
    ],
    [
      'user.rekey',
      ANNA,
      { from: 'a', to: 'b' },
      'Changed the sign-in ID of a person',
      'Anna Petrova',
    ],
    [
      'user.groups_changed',
      ANNA,
      { added: ['ops'], removed: [] },
      'Groups changed',
      'Anna Petrova',
    ],
    ['user.profile_changed', ANNA, { fields: ['name'] }, 'Name or email changed', 'Anna Petrova'],
    [
      'artifact.submit',
      'subagent/qa',
      { versionId: GROUP },
      'Submitted a change of a subagent for review',
      'qa',
    ],
    ['auth.login', null, { via: 'oidc' }, 'Signed in', null],
    // A service account the provider sent: only this refusal names whom it is about.
    ['auth.login_failed', ANNA, { reason: 'service_account' }, 'Could not sign in', 'Anna Petrova'],
    ['auth.login_failed', null, { reason: 'not_allowed', sub: 'x' }, 'Could not sign in', null],
    ['auth.link_issued', ANNA, {}, 'Created a sign-in link for a person', 'Anna Petrova'],
    [
      'auth.token_ip_locked',
      null,
      { retryAfterSec: 60 },
      'Too many refused tokens from an address',
      null,
    ],
    [
      'scim.token_ip_locked',
      null,
      { retryAfterSec: 60 },
      'Too many refused SCIM tokens from an address',
      null,
    ],
    [
      'secrets.key_check_reset',
      null,
      { via: 'cli', removed: true },
      'Reset the check of the encryption key',
      null,
    ],
    [
      'secrets.key_check_reset',
      null,
      { via: 'cli', removed: false },
      'Tried to reset the check of the encryption key, there was none',
      null,
    ],
    ['token.create', GROUP, { name: 'laptop', prefix: 'sk_a' }, 'Created a token', 'laptop'],
    [
      'token.create',
      GROUP,
      { name: 'ci', prefix: 'sk_a', for: ANNA },
      'Created a token for a service account',
      'ci',
    ],
    ['token.rotate', GROUP, { name: 'laptop', replaced: 1 }, 'Renewed a token', 'laptop'],
    ['token.revoke', GROUP, {}, 'Revoked a token', null],
    [
      'oauth.grant',
      GROUP,
      { clientId: GROUP, clientName: 'Claude Code' },
      'Allowed an agent',
      'Claude Code',
    ],
    ['oauth.deny', GROUP, { clientId: GROUP, clientName: '' }, 'Refused an agent', null],
    ['oauth.revoke', GROUP, { reason: 'user' }, 'Disconnected an agent', null],
    ['connection.connect', 'gitlab', {}, 'Signed in to a service', 'GitLab'],
    [
      'connection.connect',
      'gitlab',
      { userId: ANNA },
      'Signed a service account in to a service',
      'GitLab',
    ],
    ['connection.pat_saved', 'gitlab', {}, 'Saved an access token for a service', 'GitLab'],
    [
      'connection.pat_saved',
      'gitlab',
      { userId: ANNA },
      'Saved an access token of a service account for a service',
      'GitLab',
    ],
    ['connection.disconnect', 'jira', {}, 'Disconnected a service', 'jira'],
    [
      'connection.disconnect',
      'gitlab',
      { userId: ANNA },
      'Disconnected a service account from a service',
      'GitLab',
    ],
    // By the gateway: the account need not be a service account.
    [
      'connection.disconnect',
      'gitlab',
      { via: 'user_disabled', userId: ANNA },
      'Disconnected a service of an account that was disabled',
      'GitLab',
    ],
    [
      'connection.disconnect',
      'gitlab',
      { via: 'connect_check', userId: ANNA },
      'Disconnected a service',
      'GitLab',
    ],
    [
      'connection.expired',
      'gitlab',
      { reason: 'token_expired' },
      'Sign-in to a service expired',
      'GitLab',
    ],
    [
      'audit.sink_failing',
      null,
      { sink: 'webhook', reason: 'timeout' },
      'Audit records could not be sent',
      'webhook',
    ],
    // Records that are not sealed yet are among the problems, but are none.
    ['audit.verified', null, { problems: 0, unsealed: 0 }, 'Checked the audit log', null],
    ['audit.verified', null, { problems: 2, unsealed: 2 }, 'Checked the audit log', null],
    [
      'audit.verified',
      null,
      { problems: 3, unsealed: 2 },
      'Checked the audit log, problems found',
      null,
    ],
    [
      'audit.verified',
      null,
      { problems: 2, unsealed: 0 },
      'Checked the audit log, problems found',
      null,
    ],
    ['audit.verified', null, { problems: 2 }, 'Checked the audit log', null],
    ['audit.verified', null, { problems: 2, unsealed: '0' }, 'Checked the audit log', null],
    ['audit.verified', null, { problems: '2', unsealed: 0 }, 'Checked the audit log', null],
    ['server.renamed', 'gitlab', {}, 'server.renamed', 'GitLab'],
    ['thing.done', GROUP, {}, 'thing.done', null],
  ])('%s of %s with %j', (action, target, meta, what, name) => {
    expect(told(action, { target, meta })).toEqual([what, name]);
  });

  it('a sign-in that restores the access is about the person who signed in', () => {
    const over = { target: null, actorId: ANNA, meta: { via: 'oidc' } };
    expect(told('auth.access_restored', over)).toEqual(['Restored access', 'Anna Petrova']);
  });

  it('nobody stands in for the target of another record', () => {
    const over = { target: null, actorId: ANNA };
    expect(told('user.disable', over)).toEqual(['Disabled an account', null]);
    expect(told('auth.access_suspended', over)).toEqual(['Suspended access', null]);
  });

  it('calls a folder that is archived no more restored, as its page does', () => {
    expect(told('folder.unarchive')[0]).toBe('Restored a folder');
  });

  it('says nothing of a target that has only an id', () => {
    expect(told('user.block', { target: GONE })).toEqual(['Blocked a person', null]);
    expect(told('group.delete', { target: GROUP })).toEqual(['Deleted a group', null]);
  });

  it.each(Object.values(GROUPS).flat())(
    '%s has words for a record without details, and no id in them',
    (action) => {
      const { what, target } = recordText(auditEntry({ action, target: GONE }), names);
      expect(what).toMatch(/^[A-Z][^.{}]+$/);
      if (/^(user|auth|group|scim|token|oauth|secrets|audit)\./.test(action))
        expect(target).toBeNull();
    },
  );

  it.each(Object.values(GROUPS).flat())('%s: details of another kind do no harm', (action) => {
    const odd = {
      name: 7,
      for: {},
      userId: 1,
      clientName: [],
      sink: null,
      via: 3,
      to: [],
      servers: 1,
    };
    expect(told(action, { target: null, meta: odd })).toEqual([expect.any(String), null]);
  });
});

describe('actorOf', () => {
  it('a person has a name, or none that is known', () => {
    expect(who({ actorId: ANNA, via: 'scim' })).toEqual({ name: 'Anna Petrova', person: true });
    expect(who({ actorId: GONE })).toEqual({ name: null, person: true });
    expect(who({ actorId: GONE }, true)).toEqual({ name: 'Someone who was removed', person: true });
    expect(who({ actorId: ANNA, action: 'auth.login_failed' }).name).toBe('Anna Petrova');
  });

  it.each([
    ['server.sync', 'scheduler', 'System'],
    ['user.provision', 'cli', 'System'],
    ['user.disable', 'scim', 'Identity provider'],
    ['auth.login_failed', null, 'Not known'],
    ['auth.token_ip_locked', null, 'Not known'],
    ['scim.token_ip_locked', 'scim', 'Not known'],
    ['server.create', null, 'System'],
  ] as const)('without a person %s through %s is by: %s', (action, via, name) => {
    expect(who({ actorId: null, action, via })).toEqual({ name, person: false });
  });
});

describe('peopleOf', () => {
  it.each<[string, string | null, string | null, string[]]>([
    ['server.create', ANNA, 'gitlab', [ANNA]],
    ['user.create', null, GONE, [GONE]],
    ['auth.access_suspended', ANNA, GONE, [ANNA, GONE]],
    ['auth.login', ANNA, null, [ANNA]],
    ['scim.change_refused', null, GONE, [GONE]],
    // Ids, but of a group and of a token.
    ['group.create', null, GROUP, []],
    ['token.revoke', null, GROUP, []],
    ['user.create', null, 'svc-ci', []],
  ])('%s by %s about %s', (action, actorId, target, ids) => {
    expect(peopleOf(auditEntry({ action, actorId, target }))).toEqual(ids);
  });
});
