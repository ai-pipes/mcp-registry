import {
  initialState,
  PREFIX_MAX,
  type FieldErrors,
  type FieldName,
  type FormState,
} from './formModel.ts';

/** The steps of adding a server, in order. */
export const STEPS = ['address', 'signIn', 'access'] as const;
export type Step = (typeof STEPS)[number];

const FIELDS: Record<FieldName, Step> = {
  slug: 'address',
  name: 'address',
  description: 'address',
  url: 'address',
  kind: 'signIn',
  header: 'signIn',
  template: 'signIn',
  authorizeUrl: 'signIn',
  tokenUrl: 'signIn',
  revokeUrl: 'signIn',
  clientId: 'signIn',
  scopes: 'signIn',
  params: 'signIn',
  secret: 'signIn',
  groups: 'access',
  users: 'access',
  timeoutMs: 'access',
  dailyLimit: 'access',
};
const isField = (name: string): name is FieldName => Object.hasOwn(FIELDS, name);

/** The step that has a field. */
export const stepOf = (field: FieldName): Step => FIELDS[field];

/** The errors of the fields that `keep` names; undefined when there is none. */
export function errorsOf(
  errors: FieldErrors,
  keep: (field: FieldName) => boolean,
): FieldErrors | undefined {
  const kept = Object.entries(errors).filter(([name]) => isField(name) && keep(name));
  return kept.length > 0 ? Object.fromEntries(kept) : undefined;
}

/** The prefix a name suggests; '' when there is nothing in it to make one of. */
export const prefixFrom = (name: string): string =>
  name
    .toLowerCase()
    .replaceAll(/[^a-z0-9]+/g, '-')
    .replace(/^[-0-9]+/, '')
    .slice(0, PREFIX_MAX)
    .replace(/-$/, '');

/** A server of which nothing is known yet. */
export const newServer = (): FormState => ({ ...initialState(), kind: 'oauth_user' });
