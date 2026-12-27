import { z } from 'zod';

export const Role = z.enum(['admin', 'member']);

/** `GET /api/auth/me` */
export const MeResponse = z.object({
  userId: z.string(),
  name: z.string(),
  role: Role,
  groups: z.array(z.string()),
  /**
   * The address agents connect to, `<PUBLIC_URL>/mcp`. Optional only because older servers (the
   * compatibility reference, a replica during a rolling update) do not send it; this server always does.
   */
  mcpUrl: z.string().optional(),
});
export type MeResponse = z.infer<typeof MeResponse>;

/** `GET /api/auth/login?returnTo=` */
export const LoginQuery = z.object({ returnTo: z.string().max(2048).default('/') });

/** `GET /api/auth/methods`: how this server lets people sign in. */
export const AuthMethods = z.object({ oidc: z.boolean(), links: z.boolean() });
export type AuthMethods = z.infer<typeof AuthMethods>;

/** `POST /api/auth/link`: the one-time code from a sign-in link. */
export const LinkLoginBody = z.object({ code: z.string().min(1).max(100) });
export type LinkLoginBody = z.infer<typeof LinkLoginBody>;

/** `GET /api/auth/callback` — either a code or an error from the provider. */
export const CallbackQuery = z.object({
  state: z.string().min(1).max(256),
  code: z.string().min(1).max(4096),
  /** RFC 9207 issuer identification, sent by providers that advertise support for it. */
  iss: z.string().max(2048).optional(),
});

/** `POST /api/tokens` */
export const CreateTokenRequest = z.object({
  name: z.string().trim().min(1).max(100),
  /** Lifetime in days; absent means the server's maximum (API_TOKEN_MAX_DAYS). */
  days: z.number().int().min(1).max(3650).optional(),
});
export type CreateTokenRequest = z.infer<typeof CreateTokenRequest>;

/** `POST /api/tokens/:id/rotate`: a new token with the same name replaces the live ones. */
export const RotateTokenRequest = z.object({
  /** Lifetime of the new token in days; absent means the server's maximum (API_TOKEN_MAX_DAYS). */
  days: z.number().int().min(1).max(3650).optional(),
  /** How long the replaced tokens keep working (never past their own expiry); absent means 24. */
  graceHours: z.number().int().min(0).max(720).optional(),
});
export type RotateTokenRequest = z.infer<typeof RotateTokenRequest>;

export const CreateTokenResponse = z.object({
  id: z.string(),
  prefix: z.string(),
  /** Shown once; only its SHA-256 is stored. */
  token: z.string(),
  /** When the token stops working (ISO 8601). */
  expiresAt: z.string(),
});
export type CreateTokenResponse = z.infer<typeof CreateTokenResponse>;

export const TokenSummary = z.object({
  id: z.string(),
  name: z.string(),
  prefix: z.string(),
  createdAt: z.string(),
  lastUsedAt: z.string().nullable(),
  revokedAt: z.string().nullable(),
  expiresAt: z.string(),
});
export type TokenSummary = z.infer<typeof TokenSummary>;

export const UserSummary = z.object({
  id: z.string(),
  name: z.string(),
  email: z.string().nullable(),
  role: Role,
  groups: z.array(z.string()),
  disabled: z.boolean(),
  createdAt: z.string(),
  lastLoginAt: z.string().nullable(),
  /** When a refused sign-in suspended the person's tokens and sessions; null when not suspended. */
  accessSuspendedAt: z.string().nullable(),
  /** `service`: a service account, which never signs in and acts only through its API tokens. */
  kind: z.enum(['person', 'service']),
  /** The OIDC subject of a person; the `svc-...` name of a service account (`create-token <sub>`). */
  sub: z.string(),
  /**
   * Whether the identity provider owns the person now (linked through SCIM and the directory mode
   * on): their name, email, groups, role and being enabled are the provider's. Optional in the
   * schema only because 2.4.0, which the compatibility suite validates against the same schema,
   * does not send it; this server always does.
   */
  directoryManaged: z.boolean().optional(),
  /** Whether the person is linked to the identity provider, whatever the directory mode (`POST /api/users/:id/unlink` drops it). Optional for the same reason. */
  linked: z.boolean().optional(),
  /** Whether an admin blocked a directory-managed person; the identity provider cannot lift it. Sent as `directoryManaged`. */
  blocked: z.boolean().optional(),
});
export type UserSummary = z.infer<typeof UserSummary>;

/**
 * `GET /api/users/expiring-tokens` (admin): the tokens of enabled service accounts that expire within
 * 14 days, or did so within the last 14 days after having been used; the earliest expiry first. The
 * tokens of one account and name are one agent: the newest live one counts, or the one that expired
 * last if none is live, so a token that was replaced is not here.
 */
export const ExpiringServiceTokens = z.array(
  z.object({
    tokenId: z.string(),
    userId: z.string(),
    /** The name of the service account. */
    userName: z.string(),
    /** The name of the token. */
    name: z.string(),
    /** In the past for one that has expired. */
    expiresAt: z.string(),
    /** The last use of any live token of the name; of an expired one its own. */
    lastUsedAt: z.string().nullable(),
  }),
);
export type ExpiringServiceTokens = z.infer<typeof ExpiringServiceTokens>;

/** `POST /api/users/:id/disabled` */
export const SetDisabledRequest = z.object({ disabled: z.boolean() });
export type SetDisabledRequest = z.infer<typeof SetDisabledRequest>;

/** `POST /api/users/service-accounts` (admin): a service account, owned by the admin who creates it. */
export const CreateServiceAccountRequest = z.object({
  name: z.string().trim().min(1).max(100),
  groups: z.array(z.string()).max(50),
});
export type CreateServiceAccountRequest = z.infer<typeof CreateServiceAccountRequest>;

/** `PUT /api/users/:id/groups` (admin): the groups of a service account, replaced whole. */
export const SetGroupsRequest = z.object({ groups: z.array(z.string()).max(50) });
export type SetGroupsRequest = z.infer<typeof SetGroupsRequest>;

/** A member of a local group: a person or a service account. */
export const LocalGroupMember = z.object({
  id: z.string(),
  name: z.string(),
  kind: z.enum(['person', 'service']),
});
export type LocalGroupMember = z.infer<typeof LocalGroupMember>;

/** A local group (`local:<name>`), kept by the gateway: its members get its name among their groups. */
export const LocalGroup = z.object({
  id: z.string(),
  name: z.string(),
  members: z.array(LocalGroupMember),
  createdAt: z.string(),
});
export type LocalGroup = z.infer<typeof LocalGroup>;

/** `GET /api/groups` (admin): every local group, by name. */
export const LocalGroupList = z.array(LocalGroup);
export type LocalGroupList = z.infer<typeof LocalGroupList>;

/** `POST /api/groups` (admin): `local:` and lower-case words joined by dashes, at most 100 characters. */
export const CreateGroupRequest = z.object({ name: z.string().trim().min(1).max(100) });
export type CreateGroupRequest = z.infer<typeof CreateGroupRequest>;

/** `PUT /api/groups/:id/members` (admin): the members (people and service accounts), replaced whole. */
export const SetMembersRequest = z.object({ userIds: z.array(z.string()).max(1000) });
export type SetMembersRequest = z.infer<typeof SetMembersRequest>;

/** `GET /api/groups/known` (admin): the local groups and the groups people and service accounts have, sorted. */
export const KnownGroups = z.array(z.string());
export type KnownGroups = z.infer<typeof KnownGroups>;
