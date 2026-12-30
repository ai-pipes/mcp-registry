import { FolderPolicy } from '@mcp/contracts';
import { isApiError } from '@/api/errors.ts';
import { sameAccess } from '@/artifacts/accessText.ts';
import { strings } from '@/strings.ts';
import {
  accessFieldOf,
  accessInputOf,
  accessValueOf,
  type AccessValue,
} from '../access/accessModel.ts';

export type PolicyField = 'visibility' | 'publishers' | 'reviewers';
const POLICY_FIELDS: readonly PolicyField[] = ['visibility', 'publishers', 'reviewers'];
const policyField = (p: unknown) => POLICY_FIELDS.find((f) => f === p);

export interface PolicyForm {
  visibility: AccessValue;
  publishers: AccessValue;
  /** Who approves changes; `some` are the `reviewers`. */
  review: 'none' | 'everyone' | 'some';
  /** Kept while nobody or everyone is picked; not sent then. */
  reviewers: AccessValue;
}

export type PolicyErrors = Partial<Record<PolicyField, { groups?: string; users?: string }>>;

/**
 * The form for a policy; none is the open default. Reviewers absent start as an empty group list,
 * so switching review on asks who reviews rather than letting everyone review (F14).
 */
export function policyFormOf(p?: FolderPolicy): PolicyForm {
  let review: PolicyForm['review'] = 'none';
  if (p?.review === 'required') review = p.reviewers?.kind === 'all' ? 'everyone' : 'some';
  return {
    visibility: accessValueOf(p?.visibility),
    publishers: accessValueOf(p?.publishers),
    review,
    reviewers: p?.reviewers
      ? accessValueOf(p.reviewers)
      : { kind: 'groups', groups: [], groupsDraft: '', users: [] },
  };
}

/** The accesses the form sends: reviewers only with a review. */
function sentAccesses({ visibility, publishers, review, reviewers }: PolicyForm) {
  const sent: [PolicyField, AccessValue][] = [
    ['visibility', visibility],
    ['publishers', publishers],
  ];
  if (review !== 'none') {
    sent.push(['reviewers', { ...reviewers, kind: review === 'everyone' ? 'all' : 'groups' }]);
  }
  return sent;
}

/** Whether both say the same about everything; rules that are not known are like no others. */
export function sameRules(a: FolderPolicy | undefined, b: FolderPolicy | undefined): boolean {
  if (!a || !b || a.review !== b.review) return false;
  if (!sameAccess(a.visibility, b.visibility) || !sameAccess(a.publishers, b.publishers)) {
    return false;
  }
  if (a.review === 'none') return true;
  return a.reviewers && b.reviewers
    ? sameAccess(a.reviewers, b.reviewers)
    : a.reviewers === b.reviewers;
}

/** The request body for the form, or the errors under the access fields. */
export function policyBodyOf(
  f: PolicyForm,
):
  | { ok: true; body: FolderPolicy }
  | { ok: false; errors: PolicyErrors; /** An issue that names no access field. */ form?: string } {
  const errors: PolicyErrors = {};
  const body: Record<string, unknown> = { review: f.review === 'none' ? 'none' : 'required' };
  for (const [field, value] of sentAccesses(f)) {
    const access = accessInputOf(value);
    body[field] = access;
    if (access.kind !== 'groups') continue;
    if (access.groups.length + (access.users?.length ?? 0) === 0) {
      errors[field] = { groups: strings.folderRules.whoRequired };
    } else if (access.groups.some((g) => g.includes('\0'))) {
      errors[field] = { groups: strings.folderRules.groupNul };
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

/** The access field a refusal of the sent form belongs to, or null for the form alert. */
export function refusalOf(error: unknown, sent: PolicyForm): PolicyErrors | null {
  if (!isApiError(error)) return null;
  const named = policyErrorOf(error.code, error.message);
  if (named) return { [named.field]: { [named.sub]: named.text } };
  // `unknown user <id>` names no access: the one listing that person (the first, if several).
  const id = /^unknown user (\S+)$/.exec(error.message)?.[1];
  if (id !== undefined && accessFieldOf(error.code, error.message) === 'users') {
    const found = sentAccesses(sent).find(
      ([, { kind, users }]) => kind === 'groups' && users.includes(id),
    );
    if (found) return { [found[0]]: { users: error.message } };
  }
  return null;
}
