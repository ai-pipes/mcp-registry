const MAX_VERSION = 2_147_483_647;

/**
 * The `?version=` of an artifact page: `undefined` without it, the number for a decimal 1 to
 * 2147483647 (no sign, no leading zero, nothing else), `'invalid'` otherwise.
 */
export function parseVersionParam(raw: string | null): number | undefined | 'invalid' {
  if (raw === null) return undefined;
  if (!/^[1-9]\d*$/.test(raw)) return 'invalid';
  const n = Number(raw);
  return n <= MAX_VERSION ? n : 'invalid';
}
