import type { AccessInput } from '@mcp/contracts';
import { isApiError } from '@/api/errors.ts';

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

/** An access that names nobody: the server does not take it. */
export const isNobody = (access: AccessInput): boolean =>
  access.kind === 'groups' && access.groups.length + (access.users?.length ?? 0) === 0;

export interface AccessErrors {
  groups?: string;
  users?: string;
  /** About neither of the two. */
  form?: unknown;
}

/** Where to show what an edit of an access failed with. */
export function accessErrorsOf(error: unknown): AccessErrors {
  if (!isApiError(error)) return { form: error };
  const sub = /^access\.(groups|users)(?:\.\d+)?: (.*)$/s.exec(error.message);
  if (sub) return sub[1] === 'users' ? { users: sub[2] ?? '' } : { groups: sub[2] ?? '' };
  const field = accessFieldOf(error.code, error.message);
  return field ? { [field]: error.message } : { form: error };
}
