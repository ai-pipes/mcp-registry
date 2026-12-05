import { z } from 'zod';

/** `GET /api/oauth/requests/:id`: what the consent page shows of a pending authorization. */
export const AuthorizationView = z.object({
  /** The name the client registered with (`MCP client` when it gave none). */
  clientName: z.string(),
  /** The https address the client registered as its home page; null when it gave none. */
  clientUri: z.string().nullable(),
  /** Host (and port) of the address the browser returns to. */
  redirectHost: z.string(),
  scope: z.string(),
});
export type AuthorizationView = z.infer<typeof AuthorizationView>;

/** `POST /api/oauth/requests/:id/decision` */
export const DecisionRequest = z.object({ allow: z.boolean() });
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
