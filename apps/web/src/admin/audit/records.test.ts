import type { AuditEntry } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { auditEntry } from '../../../test/fixtures.ts';
import { CHANGE_ACTIONS } from './actions.ts';
import { recordText } from './records.ts';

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
    ['skillset.baseline_set', 'release-notes', {}, 'Set the baseline of a skill', 'release-notes'],
    [
      'skillset.baseline_remove',
      'release-notes',
      {},
      'Removed the baseline of a skill',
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

  it('says nothing of a target that has only an id', () => {
    expect(told('user.block', { target: GONE })).toEqual(['Blocked a person', null]);
    expect(told('group.delete', { target: GROUP })).toEqual(['Deleted a group', null]);
  });

  it.each(CHANGE_ACTIONS)(
    '%s has words for a record without details, and no id in them',
    (action) => {
      const { what, target } = recordText(auditEntry({ action, target: GONE }), names);
      expect(what).toMatch(/^[A-Z][^.{}]+$/);
      if (/^(user|auth|group|scim|secrets)\./.test(action)) expect(target).toBeNull();
    },
  );

  // The limit of `actions` in GET /api/audit.
  it('asks for as many actions as the server takes', () => {
    expect(CHANGE_ACTIONS.length).toBeLessThanOrEqual(60);
  });
});
