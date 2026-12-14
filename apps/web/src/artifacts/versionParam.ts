const MAX_VERSION = 2_147_483_647;

/** A decimal 0 to 2147483647 (no sign, no leading zero, nothing else); undefined otherwise. */
export function parseDecimal(raw: string | null): number | undefined {
  if (raw === null || !/^(0|[1-9]\d*)$/.test(raw)) return undefined;
  const n = Number(raw);
  return n <= MAX_VERSION ? n : undefined;
}

/**
 * The `?version=` of an artifact page: `undefined` without it, the number for a decimal 1 to
 * 2147483647, `'invalid'` otherwise.
 */
export function parseVersionParam(raw: string | null): number | undefined | 'invalid' {
  if (raw === null) return undefined;
  const n = parseDecimal(raw);
  return n !== undefined && n >= 1 ? n : 'invalid';
}
