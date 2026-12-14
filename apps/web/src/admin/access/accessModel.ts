import type { AccessInput } from '@mcp/contracts';

/** An access as edited in `AccessFieldset`: the lists are kept when "everyone" is picked. */
export interface AccessValue {
  kind: 'all' | 'groups';
  /** The groups picked, in order. */
  groups: string[];
  /** A group name still typed in the groups input: saved with the others. */
  groupsDraft: string;
  /** The people (and service accounts) granted by id. */
  users: string[];
}

/** The value to edit for an access; none is everyone. */
export function accessValueOf(a?: AccessInput): AccessValue {
  if (a?.kind !== 'groups') return { kind: 'all', groups: [], groupsDraft: '', users: [] };
  return { kind: 'groups', groups: [...a.groups], groupsDraft: '', users: [...(a.users ?? [])] };
}

/** The access to send: the groups picked plus the one still typed, without repeats. */
export function accessInputOf(v: AccessValue): AccessInput {
  if (v.kind === 'all') return { kind: 'all' };
  const draft = v.groupsDraft.trim();
  const groups = draft === '' || v.groups.includes(draft) ? v.groups : [...v.groups, draft];
  // `users` only when someone is named: an access without people reads back as before.
  return { kind: 'groups', groups, ...(v.users.length > 0 ? { users: v.users } : {}) };
}

/**
 * The list an `invalid_access` refusal is about: `unknown user <id>`, `invalid user id "…"` and
 * `list at most 100 people` the people, the rest the groups; undefined for any other code.
 */
export function accessFieldOf(code: string, message: string): 'groups' | 'users' | undefined {
  if (code !== 'invalid_access') return undefined;
  return /\b(user|people)\b/i.test(message) ? 'users' : 'groups';
}
