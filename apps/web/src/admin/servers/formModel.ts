import {
  CreateServerRequest,
  UpdateServerRequest,
  type AuthInput,
  type ServerKind,
  type ServerView,
} from '@mcp/contracts';
import type { ZodIssue } from 'zod';
import { strings } from '@/strings.ts';
import {
  accessFieldOf,
  accessInputOf,
  accessValueOf,
  type AccessValue,
} from '../access/accessModel.ts';

export type AuthKind = AuthInput['kind'];

export interface FormState {
  slug: string;
  name: string;
  description: string;
  /** An MCP server or an agent; fixed once the server exists. */
  serverKind: ServerKind;
  agentId: string;
  url: string;
  /** The auth kind of an MCP server. */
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
  timeoutMs: string;
  dailyLimit: string;
  /** Keep a tool the server adds later hidden until an admin shows it. */
  hideNewTools: boolean;
  /** Kept while the auth kind has personal credentials, but not sent (see `hasPersonalCredentials`). */
  openToEcosystem: boolean;
}

export type FieldName =
  | 'agentId'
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
  'agentId',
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

export const AUTH_KINDS: AuthKind[] = ['none', 'shared_secret', 'oauth_user', 'pat_user'];
export const isAuthKind = (v: unknown): v is AuthKind => AUTH_KINDS.some((k) => k === v);
const DEFAULT_HEADER = { header: 'Authorization', template: 'Bearer {secret}' };

/** Each person's own credentials: such a server cannot be opened to the agents ecosystem. */
export const hasPersonalCredentials = (kind: AuthKind) =>
  kind === 'pat_user' || kind === 'oauth_user';

export function initialState(server?: ServerView): FormState {
  const a = server?.auth;
  const access = accessValueOf(server?.access);
  const oauth = a?.kind === 'oauth_user' ? a.oauth : undefined;
  return {
    slug: server?.slug ?? '',
    name: server?.name ?? '',
    description: server?.description ?? '',
    serverKind: server?.kind ?? 'mcp',
    agentId: server?.agentId ?? '',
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
    timeoutMs: String(server?.timeoutMs ?? 120_000),
    dailyLimit: server?.dailyLimit === null || !server ? '' : String(server.dailyLimit),
    hideNewTools: server?.newTools === 'hide',
    openToEcosystem: server?.openToEcosystem ?? false,
  };
}

/**
 * Whether saving `f` over `server` moves the place its stored secret is sent to, which makes the
 * server clear the secret: the URL of a shared-secret server, the token URL, revoke URL or client
 * ID of an OAuth one. `null` when nothing is stored or nothing moved. A mirror of the server's
 * rule, for the warning only (a change of auth kind has its own warning).
 */
export function secretResetReason(
  server: ServerView | undefined,
  f: FormState,
): 'url' | 'oauth' | null {
  if (!server?.secretSet || server.auth.kind !== f.kind) return null;
  if (server.auth.kind === 'shared_secret') return server.url !== f.url.trim() ? 'url' : null;
  if (server.auth.kind === 'oauth_user') {
    const o = server.auth.oauth;
    const moved =
      o.tokenUrl !== f.tokenUrl.trim() ||
      (o.revokeUrl ?? '') !== f.revokeUrl.trim() ||
      o.clientId !== f.clientId.trim();
    return moved ? 'oauth' : null;
  }
  return null;
}

const words = (s: string) => s.split(/[\s,]+/).filter((w) => w !== '');

/** The form's access fields as the shared `AccessFieldset` edits them. */
export function accessOf(f: FormState): AccessValue {
  return { kind: f.accessKind, groups: f.groups, groupsDraft: f.groupsDraft, users: f.users };
}

/** `f` with the access fields from `v`. */
export function withAccess(f: FormState, v: AccessValue): FormState {
  return { ...f, accessKind: v.kind, groups: v.groups, groupsDraft: v.groupsDraft, users: v.users };
}

function authOf(f: FormState): unknown {
  if (f.kind === 'none') return { kind: 'none' };
  const header = { header: f.header, template: f.template };
  if (f.kind !== 'oauth_user') return { kind: f.kind, ...header };
  const extra = Object.fromEntries(
    f.params.filter((p) => p.key.trim() !== '').map((p) => [p.key.trim(), p.value]),
  );
  return {
    kind: 'oauth_user',
    ...header,
    oauth: {
      authorizeUrl: f.authorizeUrl.trim(),
      tokenUrl: f.tokenUrl.trim(),
      ...(f.revokeUrl.trim() === '' ? {} : { revokeUrl: f.revokeUrl.trim() }),
      clientId: f.clientId.trim(),
      scopes: words(f.scopes),
      ...(Object.keys(extra).length === 0 ? {} : { extraAuthorizeParams: extra }),
    },
  };
}

function describeIssue(issue: ZodIssue): string {
  if (issue.code === 'custom' && issue.path.at(-1) === 'groups') return strings.form.accessEmpty;
  if (issue.code === 'too_small' && issue.minimum === 1) return strings.form.required;
  if (issue.code === 'too_small') return strings.form.tooSmall;
  if (issue.code === 'too_big') return strings.form.tooBig;
  if (issue.code === 'invalid_type') {
    const field = issue.path.at(-1);
    return field === 'timeoutMs' || field === 'dailyLimit'
      ? strings.form.invalidNumber
      : strings.form.required;
  }
  if (issue.code === 'invalid_format' || /http/.test(issue.message)) return strings.form.invalidUrl;
  return strings.form.invalid;
}

function fieldOf(path: readonly PropertyKey[]): FieldName | undefined {
  // `access.groups.0` and `auth.oauth.scopes.2` end in an index; the field is the last name.
  return path.toReversed().find(isFieldName);
}

export type Built =
  | { ok: true; body: Record<string, unknown>; secret: string | undefined }
  | { ok: false; errors: FieldErrors };

/** `f` as a server of `kind`: an agent is never open to everyone. */
export function withServerKind(f: FormState, kind: ServerKind): FormState {
  return { ...f, serverKind: kind, accessKind: kind === 'a2a' ? 'groups' : f.accessKind };
}

/** The request body for the form, or the schema errors keyed by field. */
export function build(f: FormState, mode: 'create' | 'edit'): Built {
  const body: Record<string, unknown> = {
    ...(mode === 'create' ? { slug: f.slug.trim() } : {}),
    name: f.name.trim(),
    description: f.description.trim(),
    // An agent's address comes from its card and it takes no auth settings of its own.
    ...(f.serverKind === 'a2a'
      ? { kind: 'a2a', agentId: f.agentId }
      : { url: f.url.trim(), auth: authOf(f) }),
    access: accessInputOf(accessOf(f)),
    timeoutMs: f.timeoutMs.trim() === '' ? undefined : Number(f.timeoutMs),
    dailyLimit: f.dailyLimit.trim() === '' ? null : Number(f.dailyLimit),
    newTools: f.hideNewTools ? 'hide' : 'show',
    ...(f.serverKind === 'a2a'
      ? {}
      : { openToEcosystem: f.openToEcosystem && !hasPersonalCredentials(f.kind) }),
  };
  if (f.serverKind === 'a2a' && f.agentId === '') {
    return { ok: false, errors: { agentId: strings.form.agentRequired } };
  }
  const secret = f.serverKind === 'a2a' || f.secret === '' ? undefined : f.secret;
  const schema = mode === 'create' ? CreateServerRequest : UpdateServerRequest;
  const parsed = schema.safeParse({ ...body, ...(secret === undefined ? {} : { secret }) });
  if (parsed.success) return { ok: true, body: parsed.data, secret };
  const errors: FieldErrors = {};
  for (const issue of parsed.error.issues) {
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
  if (fromPath) return { field: fromPath, text: message.slice(prefix![0].length) };
  const access = accessFieldOf(code, message);
  if (access) return { field: access, text: message };
  if (code === 'invalid_auth') {
    // Before the word tests: a header name may itself contain "secret" or "template".
    if (message.startsWith('header name ')) return { field: 'header', text: message };
    if (/scope/i.test(message)) return { field: 'scopes', text: message };
    if (/template|secret/i.test(message)) return { field: 'template', text: message };
    if (/header/i.test(message)) return { field: 'header', text: message };
    return { field: 'kind', text: message };
  }
  if (/url/i.test(message)) return { field: 'url', text: message };
  if (/slug/i.test(message)) return { field: 'slug', text: message };
  return undefined;
}
