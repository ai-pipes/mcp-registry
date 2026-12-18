// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The runner serves only a licensed gateway (design 8): the gateway sends its licence key with
// every start, and the runner checks it offline with the issuer's public keys, as
// ee/platform/license reads it. Nothing here keeps, logs or returns the key.
import { createHash, createPublicKey, verify } from 'node:crypto';
import type { KeyObject } from 'node:crypto';
import { gracePeriodMs, issuerKeys } from './licence-keys.ts';

export type LicenceCheck = 'ok' | 'missing' | 'invalid' | 'no_feature' | 'expired';

// The feature a gateway's licence must list.
const feature = 'code_mode';
const prefix = 'mrl1';
// The DER prefix of an Ed25519 public key in SPKI form; the raw 32 bytes follow it.
const spkiPrefix = Buffer.from('302a300506032b6570032100', 'hex');
const base64url = /^[A-Za-z0-9_-]*$/;
const rfc3339 =
  /^(\d{4})-(\d{2})-(\d{2})T(\d{1,2}):(\d{2}):(\d{2})([.,]\d+)?(Z|([+-])(\d{2}):(\d{2}))$/;

const parsed = new WeakMap<Readonly<Record<string, string>>, Map<string, KeyObject>>();

// publicKeys turns raw base64 keys by kid into key objects, once per map.
function publicKeys(keys: Readonly<Record<string, string>>): Map<string, KeyObject> {
  let out = parsed.get(keys);
  if (out === undefined) {
    out = new Map(
      Object.entries(keys).map(([kid, raw]) => [
        kid,
        createPublicKey({
          key: Buffer.concat([spkiPrefix, Buffer.from(raw, 'base64')]),
          format: 'der',
          type: 'spki',
        }),
      ]),
    );
    parsed.set(keys, out);
  }
  return out;
}

// decode reads canonical base64url without padding, or returns undefined.
function decode(s: string): Buffer | undefined {
  if (!base64url.test(s)) {
    return undefined;
  }
  const b = Buffer.from(s, 'base64url');
  return b.toString('base64url') === s ? b : undefined;
}

function isRecord(x: unknown): x is Record<string, unknown> {
  return typeof x === 'object' && x !== null && !Array.isArray(x);
}

// time reads an RFC 3339 time as Go's time.Parse(time.RFC3339) does: calendar fields in range
// (February 29 only in a leap year, hours to 23, seconds to 59), a fraction after "." or ",", an
// hour of one or two digits, and a zone of Z or an offset of up to 24:60.
function time(x: unknown): number | undefined {
  const m = typeof x === 'string' ? rfc3339.exec(x) : null;
  if (m === null) {
    return undefined;
  }
  const field = (i: number) => Number(m[i]);
  const [year, month, dayOf, hour, minute, second] = [1, 2, 3, 4, 5, 6].map(field);
  if (
    year === undefined ||
    month === undefined ||
    dayOf === undefined ||
    hour === undefined ||
    minute === undefined ||
    second === undefined
  ) {
    return undefined;
  }
  const fraction = m[7] === undefined ? 0 : Number(`0.${m[7].slice(1)}`);
  if (
    month < 1 ||
    month > 12 ||
    dayOf < 1 ||
    dayOf > daysIn(year, month) ||
    hour > 23 ||
    minute > 59 ||
    second > 59
  ) {
    return undefined;
  }
  let offset = 0;
  if (m[8] !== 'Z') {
    const hours = field(10);
    const minutes = field(11);
    if (hours > 24 || minutes > 60) {
      return undefined;
    }
    offset = (m[9] === '-' ? -1 : 1) * (hours * 60 + minutes) * 60_000;
  }
  const t = new Date(0);
  t.setUTCFullYear(year, month - 1, dayOf);
  t.setUTCHours(hour, minute, second, 0);
  return t.getTime() + fraction * 1000 - offset;
}

function daysIn(year: number, month: number): number {
  if (month === 2) {
    const leap = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0);
    return leap ? 29 : 28;
  }
  return [4, 6, 9, 11].includes(month) ? 30 : 31;
}

// checkLicence says whether key lets a gateway start runs at now: `mrl1.<payload>.<sig>`, the
// signature Ed25519 over `mrl1.<payload>` by a key of keys, version 1, the feature code_mode, and
// now before the end of the grace (none for a trial). The reasons never carry the key.
export function checkLicence(
  key: string | undefined,
  now: Date,
  keys: Readonly<Record<string, string>> = issuerKeys,
): LicenceCheck {
  return judge(key, now.getTime(), keys).check;
}

// judge checks key at now and, for a good key, says until when it stays good.
function judge(
  key: string | undefined,
  now: number,
  keys: Readonly<Record<string, string>>,
): { check: LicenceCheck; until?: number } {
  const check = (c: LicenceCheck) => ({ check: c });
  if (key === undefined || key === '') {
    return check('missing');
  }
  const text = key.trim();
  if (/[\r\n]/.test(text)) {
    return check('invalid');
  }
  const parts = text.split('.');
  if (parts.length !== 3 || parts[0] !== prefix) {
    return check('invalid');
  }
  const [, encoded = '', signature = ''] = parts;
  const body = decode(encoded);
  const sig = decode(signature);
  if (body === undefined || sig?.length !== 64) {
    return check('invalid');
  }
  let claims: unknown;
  try {
    claims = JSON.parse(body.toString('utf8'));
  } catch {
    return check('invalid');
  }
  if (!isRecord(claims)) {
    return check('invalid');
  }
  const c = claims;
  const pub = typeof c['kid'] === 'string' ? publicKeys(keys).get(c['kid']) : undefined;
  if (c['v'] !== 1 || pub === undefined) {
    return check('invalid');
  }
  if (!verify(null, Buffer.from(`${prefix}.${encoded}`, 'ascii'), pub, sig)) {
    return check('invalid');
  }
  const iat = time(c['iat']);
  const exp = time(c['exp']);
  const features = c['features'] ?? [];
  if (
    iat === undefined ||
    exp === undefined ||
    exp <= iat ||
    typeof c['customer'] !== 'string' ||
    c['customer'].trim() === '' ||
    typeof c['seats'] !== 'number' ||
    !Number.isInteger(c['seats']) ||
    c['seats'] < 1 ||
    (c['trial'] !== undefined && typeof c['trial'] !== 'boolean') ||
    !Array.isArray(features) ||
    !features.every((f) => typeof f === 'string' && f.trim() !== '')
  ) {
    return check('invalid');
  }
  if (!features.includes(feature)) {
    return check('no_feature');
  }
  const end = c['trial'] === true ? exp : exp + gracePeriodMs;
  return now < end ? { check: 'ok', until: end } : check('expired');
}

// How long a key found good is taken as good without checking it again.
const cacheMs = 60_000;

// LicenceCache remembers good keys by their SHA-256 for a minute, never past the end of their
// grace (of exp for a trial); other answers are not kept.
export class LicenceCache {
  readonly #keys: Readonly<Record<string, string>>;
  readonly #now: () => number;
  readonly #good = new Map<string, number>();

  constructor(keys: Readonly<Record<string, string>> = issuerKeys, now: () => number = Date.now) {
    this.#keys = keys;
    this.#now = now;
  }

  check(key: string | undefined): LicenceCheck {
    if (key === undefined || key === '') {
      return 'missing';
    }
    const id = createHash('sha256').update(key).digest('hex');
    const now = this.#now();
    const until = this.#good.get(id);
    if (until !== undefined && now < until) {
      return 'ok';
    }
    this.#good.delete(id);
    const answer = judge(key, now, this.#keys);
    if (answer.until !== undefined) {
      this.#forgetOld(now);
      // Never past the end of the licence itself.
      this.#good.set(id, Math.min(now + cacheMs, answer.until));
    }
    return answer.check;
  }

  #forgetOld(now: number): void {
    for (const [id, until] of this.#good) {
      if (until <= now) {
        this.#good.delete(id);
      }
    }
  }
}
