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

export const ServerStatus = z.enum(['active', 'disabled']);

/** What a sync does with a tool name it has never seen: `hide` keeps it hidden until an admin shows it. */
export const NewTools = z.enum(['show', 'hide']);
export type NewTools = z.infer<typeof NewTools>;

/** An upstream MCP server, or an agent of the agents registry called over A2A. */
export const ServerKind = z.enum(['mcp', 'a2a']);
export type ServerKind = z.infer<typeof ServerKind>;

/** The editable part of a server. */
const ServerFields = z.object({
  name: z.string().min(1).max(100),
  description: z.string().max(500),
  /** Absent: `mcp` for a new server, the stored kind for an edit. It cannot change. */
  kind: ServerKind.optional(),
  /** The agent of an `a2a` server. It cannot change. */
  agentId: z.uuid().optional(),
  /** An `a2a` server leaves `url` and `auth` out: its address comes from the agent card. */
  url: HttpUrl.optional(),
  auth: AuthInput.optional(),
  access: AccessInput,
  timeoutMs: z.number().int().min(1000).max(600_000).default(120_000),
  dailyLimit: z.number().int().min(1).max(100_000).nullable().default(null),
  /** Absent: a new server shows them, an edit keeps the stored value. */
  newTools: NewTools.optional(),
  /** Published to the agents registry. Absent: closed for a new server, kept by an edit. */
  openToEcosystem: z.boolean().optional(),
});

/** An MCP server has an address and auth settings, an `a2a` server names an agent. */
function checkKind(
  f: { kind?: string | undefined; agentId?: unknown; url?: unknown; auth?: unknown },
  ctx: z.RefinementCtx,
) {
  const required = f.kind === 'a2a' ? (['agentId'] as const) : (['url', 'auth'] as const);
  for (const key of required) {
    if (f[key] === undefined) {
      ctx.addIssue({ code: 'invalid_type', expected: 'string', input: undefined, path: [key] });
    }
  }
}

const NewServerFields = ServerFields.extend({ slug: z.string().min(1).max(64) });

/** `POST /api/servers`; `slug` is the tool-name prefix and cannot change later. */
export const ServerInput = NewServerFields.superRefine(checkKind);
export type ServerInput = z.infer<typeof ServerInput>;

/**
 * `POST /api/servers` body: the input plus the secret for a mode that holds one (shared key or
 * OAuth client secret). The secret is write-only.
 */
export const CreateServerRequest = NewServerFields.extend({
  secret: z.string().min(1).max(4096).nullish(),
}).superRefine(checkKind);
export type CreateServerRequest = z.infer<typeof CreateServerRequest>;

/** `PUT /api/servers/:slug`: everything but the slug. */
// An edit of an `a2a` server names `kind: 'a2a'` and may leave the agent out. A body without
// `kind` is checked as MCP.
export const UpdateServerRequest = ServerFields.superRefine((f, ctx) => {
  if (f.kind !== 'a2a') checkKind(f, ctx);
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
  openToEcosystem: z.boolean().optional(),
  status: ServerStatus,
  lastSyncAt: z.string().nullable(),
  lastSyncError: z.string().nullable(),
  toolCount: z.number().int(),
  /** The MCP version the upstream spoke at the last successful sync; absent until known. */
  protocolVersion: z.string().optional(),
  /** `kind`, `agentId` and `reviewUrl` are sent for an `a2a` server only. */
  kind: ServerKind.optional(),
  agentId: z.uuid().optional(),
  /** An address of the agent card that waits for an administrator; absent without one. */
  reviewUrl: z.string().optional(),
});
export type ServerView = z.infer<typeof ServerView>;

export const ServerList = z.array(ServerView);

/** `POST /api/servers/:slug/agent-address/approve`: the waiting address the admin saw. */
export const ApproveAgentAddressRequest = z.object({ url: z.string().min(1) });
export type ApproveAgentAddressRequest = z.infer<typeof ApproveAgentAddressRequest>;

/** `POST /api/servers/:slug/sync` */
export const SyncResult = z.object({
  added: z.number().int(),
  changed: z.number().int(),
  removed: z.number().int(),
});
export type SyncResult = z.infer<typeof SyncResult>;
