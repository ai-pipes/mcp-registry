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
