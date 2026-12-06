import { z } from 'zod';

/** What the enterprise licence is worth now: no key, a key that does not verify, before its
 * expiry, within the 14 days of grace after it (never for a trial), or past that. */
export const LicenseStatus = z.enum(['none', 'invalid', 'valid', 'grace', 'expired']);
export type LicenseStatus = z.infer<typeof LicenseStatus>;

/** `GET /api/license` (admins; the enterprise edition only, the core answers 404). The key's
 * claims are null while no key verifies (`none`, `invalid`). */
export const LicenseView = z.object({
  edition: z.literal('ee'),
  status: LicenseStatus,
  customer: z.string().nullable(),
  /** Seats the licence grants: enabled people, service accounts excluded. */
  seats: z.number().int().nullable(),
  /** Enabled people now; more than `seats` only warns. */
  seatsUsed: z.number().int(),
  /** When the key expires (RFC 3339); the grace runs 14 days beyond it. */
  expiresAt: z.string().nullable(),
  /** When the licence stops counting: 14 days after `expiresAt`, `expiresAt` itself for a trial. */
  graceEndsAt: z.string().nullable(),
  trial: z.boolean(),
  features: z.array(z.string()),
});
export type LicenseView = z.infer<typeof LicenseView>;
