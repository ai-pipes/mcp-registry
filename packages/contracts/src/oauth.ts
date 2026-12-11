import { z } from 'zod';

/**
 * `POST /api/oauth/authorization`: the pending authorization the consent page shows. The request
 * id (from `/consent?request=`) is a secret, sent in the body so no access or proxy log holds it.
 */
export const AuthorizationReadRequest = z.object({ request: z.string().min(1) });
export type AuthorizationReadRequest = z.infer<typeof AuthorizationReadRequest>;

/** The answer of `POST /api/oauth/authorization`. Unknown or expired: 404 `not_found`. */
export const AuthorizationView = z.object({
  /** The name the client registered with (`MCP client` when it gave none). */
  clientName: z.string(),
  /** The https address the client registered as its home page; null when it gave none. */
  clientUri: z.string().nullable(),
  /** Host (and port) of the address the browser returns to. */
  redirectHost: z.string(),
  scope: z.string(),
  /**
   * Host (and port) of the client's metadata document URL when its client_id is that URL (Client
   * ID Metadata Documents); null for a registered client. Optional: 2.4.0 does not send it.
   */
  clientHost: z.string().nullable().optional(),
  /**
   * True when such a client's browser returns to a loopback address: the code goes to an app on
   * the person's computer, which `clientHost` does not vouch for. Optional: 2.4.0 does not send it.
   */
  loopbackRedirect: z.boolean().optional(),
});
export type AuthorizationView = z.infer<typeof AuthorizationView>;

/** `POST /api/oauth/authorization/decision` */
export const DecisionRequest = z.object({ request: z.string().min(1), allow: z.boolean() });
export type DecisionRequest = z.infer<typeof DecisionRequest>;

/** The client's redirect URI with the code (or `error=access_denied`), state and issuer. */
export const DecisionResponse = z.object({ redirectTo: z.string() });
export type DecisionResponse = z.infer<typeof DecisionResponse>;

/** A client the signed-in person allowed (`GET /api/oauth/grants`). */
export const OAuthGrantSummary = z.object({
  id: z.string(),
  clientName: z.string(),
  clientUri: z.string().nullable(),
  /** When the person allowed it (ISO 8601). */
  startedAt: z.string(),
  /** The last token refresh, or startedAt when it never refreshed (ISO 8601). */
  lastUsedAt: z.string(),
});
export type OAuthGrantSummary = z.infer<typeof OAuthGrantSummary>;

export const OAuthGrantList = z.array(OAuthGrantSummary);
export type OAuthGrantList = z.infer<typeof OAuthGrantList>;
