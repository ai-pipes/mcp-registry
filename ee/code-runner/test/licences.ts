// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Licence keys for tests, signed by the test pair of ee/platform/license (its seed is committed
// for tests only and is in no build).
import { createPrivateKey, createPublicKey, sign } from 'node:crypto';
import type { KeyObject } from 'node:crypto';
import { readFileSync } from 'node:fs';

const pkcs8Prefix = Buffer.from('302e020100300506032b657004220420', 'hex');

function privateKeyOf(seed: Buffer): KeyObject {
  return createPrivateKey({
    key: Buffer.concat([pkcs8Prefix, seed]),
    format: 'der',
    type: 'pkcs8',
  });
}

const testKey = privateKeyOf(
  Buffer.from(
    readFileSync(
      new URL('../../platform/license/testdata/test-seed.b64', import.meta.url),
      'utf8',
    ).trim(),
    'base64',
  ),
);

// A key pair no kid stands for.
export const foreignKey = privateKeyOf(Buffer.alloc(32, 7));

// testKeys holds the test pair's public key under the kid "test", as issuerKeys holds keys.
export const testKeys: Readonly<Record<string, string>> = {
  test: createPublicKey(testKey)
    .export({ format: 'der', type: 'spki' })
    .subarray(12)
    .toString('base64'),
};

export const now = Date.parse('2027-06-01T00:00:00Z');
export const day = 86_400_000;

// issue writes a key for the claims, over the defaults of a good one, as the issuing tool does.
// Times given as numbers are written in RFC 3339.
export function issue(claims: Record<string, unknown> = {}, by: KeyObject = testKey): string {
  const all: Record<string, unknown> = {
    v: 1,
    kid: 'test',
    customer: 'Acme Corp',
    seats: 5,
    features: ['scim', 'code_mode'],
    iat: now - 365 * day,
    exp: now + 30 * day,
    trial: false,
    ...claims,
  };
  for (const name of ['iat', 'exp']) {
    const t = all[name];
    if (typeof t === 'number') {
      all[name] = new Date(t).toISOString();
    }
  }
  const signed = `mrl1.${Buffer.from(JSON.stringify(all)).toString('base64url')}`;
  return `${signed}.${sign(null, Buffer.from(signed), by).toString('base64url')}`;
}
