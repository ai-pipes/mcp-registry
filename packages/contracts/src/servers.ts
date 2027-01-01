import { z } from 'zod';

const HttpUrl = z
  .url()
  .max(2048)
  .refine((u) => /^https?:\/\//i.test(u), 'must be an http(s) URL');

const Header = z.object({
  header: z.string().min(1).max(100),
  /** Contains `{secret}`, e.g. `Bearer {secret}`. */
  template: z.string().min(1).max(500),
});

/** OAuth client settings; the client secret is set separately and never read back. */
export const OAuthConfig = z.object({
  authorizeUrl: HttpUrl,
  tokenUrl: HttpUrl,
  revokeUrl: HttpUrl.optional(),
  clientId: z.string().min(1).max(500),
  scopes: z.array(z.string().min(1).max(200)).max(50),
  extraAuthorizeParams: z.record(z.string().max(100), z.string().max(1000)).optional(),
});
export type OAuthConfig = z.infer<typeof OAuthConfig>;

export const AuthInput = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('none') }),
  z.object({ kind: z.literal('shared_secret'), ...Header.shape }),
  z.object({ kind: z.literal('pat_user'), ...Header.shape }),
  z.object({ kind: z.literal('oauth_user'), oauth: OAuthConfig, ...Header.shape }),
]);
export type AuthInput = z.infer<typeof AuthInput>;

export const AccessInput = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('all') }),
  z
    .object({
      kind: z.literal('groups'),
      groups: z.array(z.string().min(1).max(200)).max(100),
      /** People granted by user id; present in a view only when someone is named. */
      users: z.array(z.uuid()).max(100).optional(),
    })
    .refine((a) => a.groups.length + (a.users?.length ?? 0) >= 1, {
      message: 'list at least one group or person',
      path: ['groups'],
    }),
]);
export type AccessInput = z.infer<typeof AccessInput>;

/** Why an access lets somebody in; `group` comes with the kind `group` only. */
export const AccessReason = z.object({
  kind: z.enum(['admin', 'everyone', 'named', 'group']),
  group: z.string().optional(),
});
export type AccessReason = z.infer<typeof AccessReason>;

export const ServerStatus = z.enum(['active', 'disabled']);

/** What a sync does with a tool name it has never seen: `hide` keeps it hidden until an admin shows it. */
export const NewTools = z.enum(['show', 'hide']);
export type NewTools = z.infer<typeof NewTools>;

/** The editable part of a server. */
const ServerFields = z.object({
  name: z.string().min(1).max(100),
  description: z.string().max(500),
  url: HttpUrl,
  auth: AuthInput,
  access: AccessInput,
  timeoutMs: z.number().int().min(1000).max(600_000).default(120_000),
  dailyLimit: z.number().int().min(1).max(100_000).nullable().default(null),
  /** Absent: a new server shows them, an edit keeps the stored value. */
  newTools: NewTools.optional(),
});

/** `POST /api/servers`; `slug` is the tool-name prefix and cannot change later. */
export const ServerInput = ServerFields.extend({ slug: z.string().min(1).max(64) });
export type ServerInput = z.infer<typeof ServerInput>;

/**
 * `POST /api/servers` body: the input plus the secret for a mode that holds one (shared key or
 * OAuth client secret). The secret is write-only.
 */
export const CreateServerRequest = ServerInput.extend({
  secret: z.string().min(1).max(4096).nullish(),
});
export type CreateServerRequest = z.infer<typeof CreateServerRequest>;

/**
 * `PUT /api/servers/:slug`: everything but the slug. With `version`, the edit is refused
 * (`server_conflict`) unless the server is still at it.
 */
export const UpdateServerRequest = ServerFields.extend({
  version: z.number().int().min(0).optional(),
});
export type UpdateServerRequest = z.infer<typeof UpdateServerRequest>;

/** `PUT /api/servers/:slug/secret`; `null` clears. */
export const SetSecretRequest = z.object({ secret: z.string().min(1).max(4096).nullable() });
export type SetSecretRequest = z.infer<typeof SetSecretRequest>;

/** `POST /api/servers/:slug/status` */
export const SetStatusRequest = z.object({ status: ServerStatus });
export type SetStatusRequest = z.infer<typeof SetStatusRequest>;

/**
 * `lastSyncError` of a server whose synchronisation found no usable connection of an administrator
 * (`SyncFailureText` in the catalog's domain).
 */
export const SYNC_NEEDS_CONNECTION = 'An administrator needs to connect this server';

/** Admin view of a server. Holds `secretSet` only: no secret and no OAuth client secret. */
export const ServerView = z.object({
  slug: z.string(),
  name: z.string(),
  description: z.string(),
  url: z.string(),
  auth: AuthInput,
  secretSet: z.boolean(),
  access: AccessInput,
  timeoutMs: z.number().int(),
  dailyLimit: z.number().int().nullable(),
  newTools: NewTools.optional(),
  status: ServerStatus,
  lastSyncAt: z.string().nullable(),
  lastSyncError: z.string().nullable(),
  toolCount: z.number().int(),
  /** The MCP version the upstream spoke at the last successful sync; absent until known. */
  protocolVersion: z.string().optional(),
  /** Moves with every save: an edit, the secret, the status; not with a sync. */
  version: z.number().int().optional(),
});
export type ServerView = z.infer<typeof ServerView>;

export const ServerList = z.array(ServerView);

/**
 * `GET /api/users/{id}/servers` (admins, signed-in session): every server by slug, and whether one
 * person or service account can use it. An account that is turned off or refused now is answered as if
 * its access were back.
 */
export const PersonServers = z.array(
  z.object({
    slug: z.string(),
    name: z.string(),
    status: ServerStatus,
    access: AccessInput,
    allowed: z.boolean(),
    /** Empty when the access does not let them in; a disabled server may have some. */
    reasons: z.array(AccessReason),
    /** The visible tools they may use; 0 unless `allowed`. */
    tools: z.number().int(),
    /** All visible tools. */
    toolCount: z.number().int(),
  }),
);
export type PersonServers = z.infer<typeof PersonServers>;

/** `POST /api/servers/:slug/sync` */
export const SyncResult = z.object({
  added: z.number().int(),
  changed: z.number().int(),
  removed: z.number().int(),
});
export type SyncResult = z.infer<typeof SyncResult>;
