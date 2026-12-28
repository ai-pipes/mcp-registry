import { AuditQuery } from '@mcp/contracts';
import { strings } from '../../strings.ts';

const t = strings.audit;

type Action = keyof typeof t.actions;
type Group = keyof typeof t.groups;

/** Every action the page has words for, by what it is about. */
export const GROUPS: Record<Group, readonly string[]> = {
  servers: [
    'server.create',
    'server.update',
    'server.status',
    'server.secret_set',
    'server.secret_clear',
    'server.new_tools',
    'server.sync',
    'tool.hide',
    'tool.unhide',
    'tool.access',
  ],
  people: [
    'user.create',
    'user.provision',
    'user.service_account_create',
    'user.enable',
    'user.disable',
    'user.block',
    'user.unblock',
    'user.role_changed',
    'user.groups_set',
    'user.rekey',
    'user.groups_changed',
    'user.profile_changed',
    'user.directory_linked',
    'user.directory_unlinked',
    'auth.access_suspended',
    'auth.access_restored',
    'group.create',
    'group.delete',
    'group.members',
    'scim.token_create',
    'scim.token_revoke',
    'scim.change_refused',
  ],
  skills: [
    'folder.create',
    'folder.edit',
    'folder.policy_set',
    'folder.policy_clear',
    'folder.archive',
    'folder.unarchive',
    'folder.import',
    'artifact.create',
    'artifact.publish',
    'artifact.submit',
    'artifact.approve',
    'artifact.reject',
    'artifact.move',
    'artifact.restore',
    'artifact.archive',
    'artifact.unarchive',
    'artifact.import',
    'skillset.baseline_set',
    'skillset.baseline_remove',
  ],
  signIns: [
    'auth.login',
    'auth.login_failed',
    'auth.logout',
    'auth.logout_all',
    'auth.link_issued',
    'auth.token_ip_locked',
    'scim.token_ip_locked',
  ],
  own: [
    'token.create',
    'token.rotate',
    'token.revoke',
    'oauth.grant',
    'oauth.deny',
    'oauth.revoke',
    'oauth.refresh_reuse',
    'connection.connect',
    'connection.pat_saved',
    'connection.disconnect',
    'connection.expired',
  ],
  keys: [
    'secrets.rotate',
    'secrets.key_check_reset',
    'audit.chain_started',
    'audit.chain_segment',
    'audit.pruned',
    'audit.sink_failing',
    'audit.sink_recovered',
    'audit.verified',
  ],
} satisfies Record<Group, Action[]>;

/**
 * The actions Overview tells of, and "All changes" here: a list of its own, not all that changes
 * something. It leaves out sign-ins; tokens, agents and services, also of service accounts; the
 * groups, name and email from the identity provider, the link to it and the sign-in ID of a person;
 * what is sent for review or refused; and the records of the log itself and of the check of the
 * encryption key.
 */
export const CHANGE_ACTIONS: readonly string[] = [
  'server.create',
  'server.update',
  'server.status',
  'server.secret_set',
  'server.secret_clear',
  'server.new_tools',
  'server.sync',
  'tool.hide',
  'tool.unhide',
  'tool.access',
  'user.create',
  'user.provision',
  'user.service_account_create',
  'user.enable',
  'user.disable',
  'user.block',
  'user.unblock',
  'user.role_changed',
  'user.groups_set',
  'auth.access_suspended',
  'auth.access_restored',
  'group.create',
  'group.delete',
  'group.members',
  'folder.create',
  'folder.edit',
  'folder.policy_set',
  'folder.policy_clear',
  'folder.archive',
  'folder.unarchive',
  'folder.import',
  'artifact.create',
  'artifact.publish',
  'artifact.approve',
  'artifact.reject',
  'artifact.move',
  'artifact.restore',
  'artifact.archive',
  'artifact.unarchive',
  'artifact.import',
  'skillset.baseline_set',
  'skillset.baseline_remove',
  'secrets.rotate',
  'scim.token_create',
  'scim.token_revoke',
] satisfies Action[];

/** What the filter "What" calls the changes, in the address too. */
const CHANGES = 'changes';

const isGroup = (value: string): value is Group => Object.hasOwn(GROUPS, value);

/** A code may be one this page does not know. It always has a dot, the other values have none. */
export const isCode = (value: string): boolean =>
  value.includes('.') && AuditQuery.shape.action.safeParse(value).success;

/**
 * What to ask the server for: `CHANGES`, a group or the code of one action. Empty for anything else,
 * which means all records.
 */
export function actionQuery(value: string): { action?: string; actions?: string } {
  if (value === CHANGES) return { actions: CHANGE_ACTIONS.join(',') };
  if (isGroup(value)) return { actions: GROUPS[value].join(',') };
  return isCode(value) ? { action: value } : {};
}

function choice(code: string): string {
  const texts: Partial<Record<string, string | ((kind: string) => string)>> = t.actions;
  const text = t.choices.actions[code] ?? texts[code] ?? code;
  return typeof text === 'string' ? text : text(t.choices.kind);
}

const groups = Object.keys(GROUPS).filter(isGroup);

/** The choices of the filter "What", but for all records. */
export const WHAT: { value: string; label: string; group?: string; keywords?: string }[] = [
  { value: CHANGES, label: t.changes },
  ...groups.map((group) => ({ value: group, label: t.groups[group] })),
  ...groups.flatMap((group) =>
    GROUPS[group].map((code) => ({
      value: code,
      label: choice(code),
      group: t.groups[group],
      keywords: code,
    })),
  ),
];
