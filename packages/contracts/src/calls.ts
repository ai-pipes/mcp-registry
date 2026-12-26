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
});
export type CallEntry = z.infer<typeof CallEntry>;

export const CallList = z.array(CallEntry);

/**
 * `GET /api/usage?tz=<IANA zone>`: the signed-in person's own calls of the last seven days, for
 * everyone with a session. `tz` is required; its calendar days are counted. Records of a call that
 * has not ended (`input_required`, `task`) are no calls.
 */
export const UsageResponse = z.object({
  /** Whether the log holds any record of the person, of any age and outcome. */
  hasCalls: z.boolean(),
  /** Exactly seven, oldest first, today last; `day` is YYYY-MM-DD. */
  days: z.array(z.object({ day: z.string(), calls: z.number().int(), failed: z.number().int() })),
  /**
   * The same seven days by server: by `calls` descending, then by name, at most 100. `server` is
   * what the agent asked for: it need not exist, and is empty for a reference without a server.
   * `signIn` and `timeout` are part of `failed`.
   */
  servers: z.array(
    z.object({
      server: z.string(),
      calls: z.number().int(),
      failed: z.number().int(),
      signIn: z.number().int(),
      timeout: z.number().int(),
    }),
  ),
});
export type UsageResponse = z.infer<typeof UsageResponse>;
