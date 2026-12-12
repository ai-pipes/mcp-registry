import { z } from 'zod';

/** The longest `action` filter of `GET /api/audit`. */
const AUDIT_ACTION_MAX = 100;

/**
 * `GET /api/audit` query; newest first, `before` is an entry id to page back from. The filters
 * combine: `actor` (a person's id), `action` (exact), `from` and `to` (inclusive, ISO date-times
 * with an offset; `to` not before `from`).
 */
export const AuditQuery = z
  .object({
    before: z
      .string()
      .regex(/^\d{1,18}$/)
      .optional(),
    limit: z.coerce.number().int().min(1).max(500).default(100),
    actor: z.uuid().optional(),
    action: z.string().max(AUDIT_ACTION_MAX).optional(),
    from: z.iso.datetime({ offset: true }).optional(),
    to: z.iso.datetime({ offset: true }).optional(),
  })
  .refine(
    (q) => q.from === undefined || q.to === undefined || Date.parse(q.to) >= Date.parse(q.from),
    {
      message: 'must not be before from',
      path: ['to'],
    },
  );
export type AuditQuery = z.infer<typeof AuditQuery>;

/** How the request that wrote an audit record came in. */
const AuditVia = z.enum(['session', 'token', 'oauth', 'scim', 'cli', 'scheduler', 'system']);

/**
 * An admin action. `meta` never carries secret values. `ip`, `requestId` and `via` are the request
 * context the record was written in: null where there was none (a sign-in has no `via`, a CLI
 * command no `ip`) and for every record written before 2.3.
 */
export const AuditEntry = z.object({
  id: z.string(),
  at: z.string(),
  actorId: z.string().nullable(),
  action: z.string(),
  target: z.string().nullable(),
  meta: z.record(z.string(), z.unknown()),
  ip: z.string().nullable(),
  requestId: z.string().nullable(),
  via: AuditVia.nullable(),
});
export type AuditEntry = z.infer<typeof AuditEntry>;

export const AuditList = z.array(AuditEntry);
