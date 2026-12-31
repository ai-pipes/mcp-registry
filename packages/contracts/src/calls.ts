import { z } from 'zod';

export const CallOutcome = z.enum([
  'ok',
  'upstream_error',
  'timeout',
  'transport_error',
  'denied:not_found',
  'denied:invalid_arguments',
  'denied:quota',
  'denied:needs_connection',
  'denied:expired',
  'denied:needs_delegation',
  'denied:needs_confirmation',
  'denied:agent_refused',
  'input_required',
  'task',
  'cancelled',
]);
export type CallOutcome = z.infer<typeof CallOutcome>;

export const DEFAULT_CALLS_LIMIT = 100;
export const MAX_CALLS_LIMIT = 500;

/**
 * `GET /api/calls` query; newest first (start time, then numeric id). `before` pages back in time;
 * with `beforeId` (the id of the last row of the previous page) the cursor is the pair, so rows
 * that share the boundary timestamp are not skipped. `beforeId` needs `before`.
 */
export const CallsQuery = z
  .object({
    user: z.uuid().optional(),
    server: z.string().min(1).max(200).optional(),
    outcome: CallOutcome.optional(),
    before: z.iso.datetime({ offset: true }).optional(),
    beforeId: z
      .string()
      .regex(/^\d{1,18}$/)
      .optional(),
    limit: z.coerce.number().int().min(1).max(MAX_CALLS_LIMIT).default(DEFAULT_CALLS_LIMIT),
  })
  .refine((q) => q.beforeId === undefined || q.before !== undefined, {
    message: 'beforeId needs before',
    path: ['beforeId'],
  });
export type CallsQuery = z.infer<typeof CallsQuery>;

/** One row of the call log: who, what, when, how it ended. Never arguments or results. */
export const CallEntry = z.object({
  id: z.string(),
  userId: z.string(),
  tokenId: z.string().nullable(),
  server: z.string(),
  tool: z.string(),
  startedAt: z.string(),
  durationMs: z.number().int(),
  outcome: CallOutcome,
  /**
   * The agent's account when the call was made on behalf of `userId`, and the registry's
   * delegation; both null otherwise. Optional in the schema only because 2.4.0, which the
   * compatibility suite validates against the same schema, does not send these three.
   */
  actorId: z.uuid().nullable().optional(),
  delegationId: z.uuid().nullable().optional(),
  /** The call token's trace id; null without one. */
  txn: z
    .string()
    .regex(/^[0-9a-f]{32}$/)
    .nullable()
    .optional(),
  /**
   * The four below are sent for a call to an agent only: the client's trace id, the call token's
   * id and the MCP client.
   */
  parentTraceId: z.string().optional(),
  jti: z.string().optional(),
  mcpClientId: z.string().optional(),
  mcpClientName: z.string().optional(),
});
export type CallEntry = z.infer<typeof CallEntry>;

export const CallList = z.array(CallEntry);
