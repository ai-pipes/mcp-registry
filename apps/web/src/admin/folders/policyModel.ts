import { FolderPolicy } from '@mcp/contracts';
import { strings } from '@/strings.ts';
import { accessInputOf, accessValueOf, type AccessValue } from '../access/accessModel.ts';

export type PolicyField = 'visibility' | 'publishers' | 'reviewers';
const POLICY_FIELDS: readonly PolicyField[] = ['visibility', 'publishers', 'reviewers'];
const policyField = (p: unknown) => POLICY_FIELDS.find((f) => f === p);

export interface PolicyForm {
  visibility: AccessValue;
  publishers: AccessValue;
  review: 'none' | 'required';
  /** Edited only with review required; sent only then. */
  reviewers: AccessValue;
}

export type PolicyErrors = Partial<Record<PolicyField, { groups?: string; users?: string }>>;

/**
 * The form for a policy; none is the open default. Reviewers absent start as an empty group list,
 * so switching review on asks who reviews rather than letting everyone review (F14).
 */
export function policyFormOf(p?: FolderPolicy): PolicyForm {
  return {
    visibility: accessValueOf(p?.visibility),
    publishers: accessValueOf(p?.publishers),
    review: p?.review ?? 'none',
    reviewers: p?.reviewers
      ? accessValueOf(p.reviewers)
      : { kind: 'groups', groups: [], groupsDraft: '', users: [] },
  };
}

/** The fields the form sends: reviewers only with review required. */
export function sentFields(f: PolicyForm): PolicyField[] {
  return f.review === 'required' ? [...POLICY_FIELDS] : ['visibility', 'publishers'];
}

/** The request body for the form, or the errors under the access fields. */
export function policyBodyOf(
  f: PolicyForm,
):
  | { ok: true; body: FolderPolicy }
  | { ok: false; errors: PolicyErrors; /** An issue that names no access field. */ form?: string } {
  const errors: PolicyErrors = {};
  const body: Record<string, unknown> = { review: f.review };
  for (const field of sentFields(f)) {
    const access = accessInputOf(f[field]);
    body[field] = access;
    if (access.kind !== 'groups') continue;
    if (access.groups.length + (access.users?.length ?? 0) === 0) {
      errors[field] = { groups: strings.form.accessEmpty };
    } else if (access.groups.some((g) => g.includes('\0'))) {
      errors[field] = { groups: strings.policy.groupNul };
    }
  }
  if (Object.keys(errors).length > 0) return { ok: false, errors };
  const parsed = FolderPolicy.safeParse(body);
  if (parsed.success) return { ok: true, body: parsed.data };
  let form: string | undefined;
  for (const issue of parsed.error.issues) {
    const field = policyField(issue.path[0]);
    const sub = issue.path[1];
    if (field && (sub === 'groups' || sub === 'users')) errors[field] ??= { [sub]: issue.message };
    else form ??= strings.form.invalid;
  }
  return form === undefined ? { ok: false, errors } : { ok: false, errors, form };
}

/**
 * The access field a server refusal names (`visibility.groups: …`, `reviewers.users.2: …`, as
 * `invalid_request` reports them), with the text after the path; undefined for the rest.
 */
export function policyErrorOf(
  code: string,
  message: string,
): { field: PolicyField; sub: 'groups' | 'users'; text: string } | undefined {
  if (code !== 'invalid_request') return undefined;
  const m = /^(\w+)\.(groups|users)(?:\.\d+)?: /.exec(message);
  const field = policyField(m?.[1]);
  if (!m || !field) return undefined;
  return { field, sub: m[2] === 'users' ? 'users' : 'groups', text: message.slice(m[0].length) };
}
