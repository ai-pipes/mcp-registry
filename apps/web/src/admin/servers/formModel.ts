import {
  CreateServerRequest,
  UpdateServerRequest,
  type AuthInput,
  type ServerView,
} from '@mcp/contracts';
import type { z, ZodIssue } from 'zod';
import { strings } from '@/strings.ts';
import {
  accessFieldOf,
  accessInputOf,
  accessValueOf,
  type AccessValue,
} from '../access/accessModel.ts';
import type { PartOf } from './useServerPart.ts';

export type AuthKind = AuthInput['kind'];

export interface FormState {
  slug: string;
  name: string;
  description: string;
  url: string;
  kind: AuthKind;
  header: string;
  template: string;
  authorizeUrl: string;
  tokenUrl: string;
  revokeUrl: string;
  clientId: string;
  scopes: string;
  params: { key: string; value: string }[];
  secret: string;
  accessKind: 'all' | 'groups';
  /** The groups picked, in order. */
  groups: string[];
  /** A group name still typed in the groups input: saved with the others. */
  groupsDraft: string;
  /** The people (and service accounts) granted by id. */
  users: string[];
  timeoutSeconds: string;
  dailyLimit: string;
  /** Keep a tool the server adds later hidden until an admin shows it. */
  hideNewTools: boolean;
}

export type FieldName =
  | 'slug'
  | 'name'
  | 'description'
  | 'url'
  | 'kind'
  | 'header'
  | 'template'
  | 'authorizeUrl'
  | 'tokenUrl'
  | 'revokeUrl'
  | 'clientId'
  | 'scopes'
  | 'params'
  | 'secret'
  | 'groups'
  | 'users'
  | 'timeoutMs'
  | 'dailyLimit';

export type FieldErrors = Partial<Record<FieldName, string>>;

const FIELD_NAMES: readonly FieldName[] = [
  'slug',
  'name',
  'description',
  'url',
  'header',
  'template',
  'authorizeUrl',
  'tokenUrl',
  'revokeUrl',
  'clientId',
  'scopes',
  'secret',
  'groups',
  'users',
  'timeoutMs',
  'dailyLimit',
];
const isFieldName = (p: PropertyKey): p is FieldName => FIELD_NAMES.some((n) => n === p);

export const AUTH_KINDS: AuthKind[] = ['oauth_user', 'pat_user', 'shared_secret', 'none'];
export const isAuthKind = (v: unknown): v is AuthKind => AUTH_KINDS.some((k) => k === v);
/** How a key or a token is sent unless somebody says otherwise. */
export const DEFAULT_HEADER = { header: 'Authorization', template: 'Bearer {secret}' };

export const PREFIX_MAX = 32;
/** What the server takes for a prefix, as `ParseSlug` has it. */
const PREFIX = /^[a-z][a-z0-9-]{1,31}$/;
export const isPrefix = (text: string) => PREFIX.test(text.trim());

/** What the server takes for no timeout. */
const DEFAULT_TIMEOUT_MS = 120_000;

/** '1.5' is 1500; '' is undefined, the usual one; what is not such a number is NaN. */
export function timeoutMsOf(seconds: string): number | undefined {
  const text = seconds.trim();
  if (text === '') return undefined;
  // Not by multiplication: 1.001 * 1000 is not whole.
  const found = /^(\d+)(?:\.(\d{0,3}))?$/.exec(text);
  return found ? Number(found[1]! + (found[2] ?? '').padEnd(3, '0')) : NaN;
}

/** '' is null, no limit; what is not a whole number is NaN. */
function dailyLimitOf(text: string): number | null {
  const digits = text.trim();
  if (digits === '') return null;
  return /^\d+$/.test(digits) ? Number(digits) : NaN;
}

export function initialState(server?: ServerView): FormState {
  const a = server?.auth;
  const access = accessValueOf(server?.access);
  const oauth = a?.kind === 'oauth_user' ? a.oauth : undefined;
  return {
    slug: server?.slug ?? '',
    name: server?.name ?? '',
    description: server?.description ?? '',
    url: server?.url ?? '',
    kind: a?.kind ?? 'none',
    header: a && a.kind !== 'none' ? a.header : DEFAULT_HEADER.header,
    template: a && a.kind !== 'none' ? a.template : DEFAULT_HEADER.template,
    authorizeUrl: oauth?.authorizeUrl ?? '',
    tokenUrl: oauth?.tokenUrl ?? '',
    revokeUrl: oauth?.revokeUrl ?? '',
    clientId: oauth?.clientId ?? '',
    scopes: oauth?.scopes.join(' ') ?? '',
    params: Object.entries(oauth?.extraAuthorizeParams ?? {}).map(([key, value]) => ({
      key,
      value,
    })),
    secret: '',
    accessKind: access.kind,
    groups: access.groups,
    groupsDraft: access.groupsDraft,
    users: access.users,
    timeoutSeconds: String((server?.timeoutMs ?? DEFAULT_TIMEOUT_MS) / 1000),
    dailyLimit: server?.dailyLimit === null || !server ? '' : String(server.dailyLimit),
    hideNewTools: server?.newTools === 'hide',
  };
}

/** A typed address as it is saved: none keeps a tab or a line break, and a pasted one may have them. */
export const addressOf = (typed: string) => typed.replaceAll(/[\t\n\r]/g, '').trim();

/**
 * Why the secret of a server with the settings `from` would go to another place with `to`: another
 * way of signing in, another URL of a shared key, another token URL, revoke URL or client ID of
 * OAuth. A mirror of the server's rule, which clears the secret then.
 */
export function secretMoves(from: FormState, to: FormState): 'kind' | 'url' | 'oauth' | null {
  if (from.kind !== to.kind) return 'kind';
  const differ = (name: 'url' | 'tokenUrl' | 'revokeUrl') =>
    addressOf(from[name]) !== addressOf(to[name]);
  if (to.kind === 'shared_secret') return differ('url') ? 'url' : null;
  if (to.kind !== 'oauth_user') return null;
  return differ('tokenUrl') || differ('revokeUrl') || from.clientId.trim() !== to.clientId.trim()
    ? 'oauth'
    : null;
}

/** Why saving `f` over `server` clears the secret that is saved; null when it does not. */
export const secretResetReason = (server: ServerView | undefined, f: FormState) =>
  server?.secretSet ? secretMoves(initialState(server), f) : null;

/** A parameter with a value that nothing can be done with. Wholly empty ones are left out. */
export const isNameless = ({ key, value }: FormState['params'][number]) =>
  key.trim() === '' && value !== '';

const words = (s: string) => s.split(/[\s,]+/).filter((w) => w !== '');

/** The form's access fields as the shared `AccessFieldset` edits them. */
export function accessOf(f: FormState): AccessValue {
  return { kind: f.accessKind, groups: f.groups, groupsDraft: f.groupsDraft, users: f.users };
}

/** `f` with the access fields from `v`. */
export function withAccess(f: FormState, v: AccessValue): FormState {
  return { ...f, accessKind: v.kind, groups: v.groups, groupsDraft: v.groupsDraft, users: v.users };
}

/** The parameters with a name, by the names. */
const paramsOf = (f: FormState) =>
  Object.fromEntries(
    f.params.filter((p) => p.key.trim() !== '').map((p) => [p.key.trim(), p.value]),
  );

function authOf(f: FormState): unknown {
  if (f.kind === 'none') return { kind: 'none' };
  const header = { header: f.header, template: f.template };
  if (f.kind !== 'oauth_user') return { kind: f.kind, ...header };
  const extra = paramsOf(f);
  return {
    kind: 'oauth_user',
    ...header,
    oauth: {
      authorizeUrl: addressOf(f.authorizeUrl),
      tokenUrl: addressOf(f.tokenUrl),
      ...(addressOf(f.revokeUrl) === '' ? {} : { revokeUrl: addressOf(f.revokeUrl) }),
      clientId: f.clientId.trim(),
      scopes: words(f.scopes),
      ...(Object.keys(extra).length === 0 ? {} : { extraAuthorizeParams: extra }),
    },
  };
}

function describeIssue(issue: ZodIssue): string {
  const field = fieldOf(issue.path);
  if (field === 'timeoutMs') return strings.form.timeoutRange;
  if (field === 'dailyLimit') return strings.form.dailyLimitRange;
  if (issue.code === 'custom' && issue.path.at(-1) === 'groups') return strings.form.accessEmpty;
  if (issue.code === 'too_small' && issue.minimum === 1) return strings.form.required;
  if (issue.code === 'too_small') return strings.form.tooSmall;
  if (issue.code === 'too_big') return strings.form.tooBig;
  if (issue.code === 'invalid_type') return strings.form.required;
  if (issue.code === 'invalid_format' || /http/.test(issue.message)) return strings.form.invalidUrl;
  return strings.form.invalid;
}

function fieldOf(path: readonly PropertyKey[]): FieldName | undefined {
  // What follows is a name somebody typed.
  if (path.includes('extraAuthorizeParams')) return 'params';
  // `access.groups.0` and `auth.oauth.scopes.2` end in an index; the field is the last name.
  return path.toReversed().find(isFieldName);
}

const SettingsSchema = UpdateServerRequest.omit({ access: true, version: true });
export type Settings = z.infer<typeof SettingsSchema>;

export type Built<T> =
  | { ok: true; body: T; secret: string | undefined }
  | { ok: false; errors: FieldErrors };

/**
 * What the form sends, or the schema errors keyed by field: a new server whole, of one that exists
 * the settings alone.
 */
export function build(f: FormState, mode: 'create'): Built<CreateServerRequest>;
export function build(f: FormState, mode: 'edit'): Built<Settings>;
export function build(
  f: FormState,
  mode: 'create' | 'edit',
): Built<CreateServerRequest | Settings> {
  const body: Record<string, unknown> = {
    ...(mode === 'create' ? { slug: f.slug.trim(), access: accessInputOf(accessOf(f)) } : {}),
    name: f.name.trim(),
    description: f.description.trim(),
    url: addressOf(f.url),
    auth: authOf(f),
    timeoutMs: timeoutMsOf(f.timeoutSeconds),
    dailyLimit: dailyLimitOf(f.dailyLimit),
    newTools: f.hideNewTools ? 'hide' : 'show',
  };
  const secret = f.secret === '' ? undefined : f.secret;
  const schema = mode === 'create' ? CreateServerRequest : SettingsSchema;
  const parsed = schema.safeParse({ ...body, ...(secret === undefined ? {} : { secret }) });
  // The server would refuse it after it has saved the settings.
  const blank = secret?.trim() === '';
  const nameless = f.kind === 'oauth_user' && f.params.some(isNameless);
  const badPrefix = mode === 'create' && !isPrefix(f.slug);
  if (parsed.success && !blank && !nameless && !badPrefix)
    return { ok: true, body: parsed.data, secret };
  const errors: FieldErrors = {
    ...(blank && { secret: strings.form.secretBlank }),
    ...(nameless && { params: strings.form.paramNameless }),
    ...(badPrefix && { slug: strings.form.slugInvalid }),
  };
  for (const issue of parsed.error?.issues ?? []) {
    const field = fieldOf(issue.path);
    if (field && errors[field] === undefined) errors[field] = describeIssue(issue);
  }
  if (Object.keys(errors).length === 0) errors.name = strings.form.invalid;
  return { ok: false, errors };
}

/** Maps a server rejection (`ErrorBody`, English message) to the field it is about. */
export function serverErrorField(
  code: string,
  message: string,
): { field: FieldName; text: string } | undefined {
  if (code === 'server_exists') return { field: 'slug', text: strings.form.slugTaken };
  const prefix = /^([\w.]+): /.exec(message);
  const fromPath = prefix ? fieldOf(prefix[1]!.split('.')) : undefined;
  // Its limits are in milliseconds.
  if (fromPath === 'timeoutMs' || message.startsWith('timeout ')) {
    return { field: 'timeoutMs', text: strings.form.timeoutRange };
  }
  if (fromPath) return { field: fromPath, text: message.slice(prefix![0].length) };
  const access = accessFieldOf(code, message);
  if (access) return { field: access, text: message };
  if (code === 'invalid_auth') {
    // Before the word tests: these quote a name, which may itself contain "secret" or "scope".
    if (message.startsWith('header name ')) return { field: 'header', text: message };
    if (message.startsWith('extra authorize ')) return { field: 'params', text: message };
    if (message.startsWith('OAuth client id ')) return { field: 'clientId', text: message };
    if (/scope/i.test(message)) return { field: 'scopes', text: message };
    if (/template|secret/i.test(message)) return { field: 'template', text: message };
    if (/header/i.test(message)) return { field: 'header', text: message };
    return { field: 'kind', text: message };
  }
  if (/url/i.test(message)) return { field: 'url', text: message };
  if (/slug/i.test(message)) return { field: 'slug', text: message };
  return undefined;
}

/** The edit of a server that changes nothing: what is saved, with the version it has. */
export function bodyOf(server: ServerView): UpdateServerRequest {
  const { name, description, url, auth, access, timeoutMs, dailyLimit, newTools, version } = server;
  return {
    name,
    description,
    url,
    auth,
    access,
    timeoutMs,
    dailyLimit,
    ...(newTools !== undefined && { newTools }),
    ...(version !== undefined && { version }),
  };
}

/** The settings that `f` sends, each under the label of its field. */
function labelled(f: FormState): Record<string, unknown> {
  const t = strings.form;
  const all = {
    [t.name]: f.name.trim(),
    [t.description]: f.description.trim(),
    [t.url]: addressOf(f.url),
    [t.signIn]: f.kind,
    [t.dailyLimit]: dailyLimitOf(f.dailyLimit),
    [t.timeout]: timeoutMsOf(f.timeoutSeconds) ?? DEFAULT_TIMEOUT_MS,
    [t.newTools]: f.hideNewTools,
  };
  if (f.kind === 'none') return all;
  const sent = { ...all, [t.header]: f.header, [t.template]: f.template };
  if (f.kind !== 'oauth_user') return sent;
  const params = Object.entries(paramsOf(f)).toSorted(([a], [b]) => (a < b ? -1 : 1));
  return {
    ...sent,
    [t.clientId]: f.clientId.trim(),
    [t.authorizeUrl]: addressOf(f.authorizeUrl),
    [t.tokenUrl]: addressOf(f.tokenUrl),
    [t.scopes]: words(f.scopes).join(' '),
    [t.revokeUrl]: addressOf(f.revokeUrl),
    // One without a name is a change too: it is refused, not passed over.
    [t.extraParams]: JSON.stringify([params, f.params.filter(isNameless)]),
  };
}

/** The labels of the settings in which two forms differ; of another way to sign in that label alone. */
export function differing(a: FormState, b: FormState): string[] {
  const [one, other] = [labelled(a), labelled(b)];
  return Object.keys(one).filter((label) => label in other && !Object.is(one[label], other[label]));
}

/** The settings of a server: everything that is edited but the access and the secret. */
export const SETTINGS: PartOf<FormState> = {
  // An older replica does not tell of new tools, and always shows them: `initialState` takes that.
  read: initialState,
  same: (a, b) => differing(a, b).length === 0,
};
