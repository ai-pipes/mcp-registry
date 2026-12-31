import { z } from 'zod';

/**
 * `GET /api/ecosystem`, `POST /api/ecosystem/link` and `.../unlink` (admin): the link to the agents
 * registry; a value there is none of is null.
 */
export const EcosystemStatus = z.object({
  /** `link`: made with a link string; `env`: the `CALL_TOKEN_*` variables. */
  source: z.enum(['link', 'env']).nullable(),
  state: z.enum(['linking', 'linked', 'refused', 'unlinked']).nullable(),
  issuer: z.string().nullable(),
  resourceId: z.string().nullable(),
  resourceName: z.string().nullable(),
  feed: z.object({
    /** Whether the gateway can read the registry's events feed now. */
    enabled: z.boolean(),
    lastSuccessAt: z.string().nullable(),
  }),
});
export type EcosystemStatus = z.infer<typeof EcosystemStatus>;

/** `POST /api/ecosystem/link`: the link string the registry's admin gave. */
export const LinkEcosystemRequest = z.object({ link: z.string().trim().min(1) });
export type LinkEcosystemRequest = z.infer<typeof LinkEcosystemRequest>;

/**
 * `GET`, `POST` and `DELETE /api/ecosystem/bridge` (admin): the gateway as an agent of the agents
 * registry, which calls other agents on behalf of people; a value there is none of is null.
 */
export const BridgeStatus = z.object({
  configured: z.boolean(),
  /** Approved by the registry and nothing wrong with the link. */
  usable: z.boolean(),
  agentId: z.string().nullable(),
  /** Of the bridge's key: the registry's admin confirms it when approving the agent. */
  thumbprint: z.string().nullable(),
  state: z.enum(['pending', 'active']).nullable(),
  /** What the registry said about the bridge card last sent. */
  cardStatus: z.enum(['published', 'pending', 'rejected']).nullable(),
  /** Why the bridge cannot work now: `no_oidc`, `no_link` or `link_changed`. */
  problem: z.string().nullable(),
  /** What the bridge card requires, one entry per `a2a` server, by slug. */
  needs: z.array(
    z.object({
      server: z.string(),
      agentId: z.string(),
      skills: z.array(z.string()),
      approved: z.boolean(),
    }),
  ),
});
export type BridgeStatus = z.infer<typeof BridgeStatus>;

/** `POST /api/ecosystem/bridge`: the agent made for the gateway in the agents registry. */
export const RegisterBridgeRequest = z.object({ agentId: z.string().trim().min(1) });
export type RegisterBridgeRequest = z.infer<typeof RegisterBridgeRequest>;

/** `GET /api/ecosystem/agents` (admin): the agents the registry lists to the bridge. */
export const RegistryAgentList = z.object({
  agents: z.array(
    z.object({
      id: z.string(),
      label: z.string(),
      protocol: z.string(),
      /** Only such an agent can be added as a server. */
      acceptsDelegated: z.boolean(),
      skills: z.array(z.object({ id: z.string(), name: z.string() })),
    }),
  ),
});
export type RegistryAgentList = z.infer<typeof RegistryAgentList>;
