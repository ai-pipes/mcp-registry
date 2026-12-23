// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The gateway's protocol types generated from the protocol schema, and the grace period of the
// licence keys the runner builds in.
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vite-plus/test';
import { generate } from '../scripts/protocol-gen.ts';

const read = (path: string): string => readFileSync(new URL(path, import.meta.url), 'utf8');

describe('generated files', () => {
  it('the Go protocol file is up to date', () => {
    expect(generate(read('../protocol.schema.json'))).toBe(
      read('../../modules/codemode/infra/runner/protocol_gen.go'),
    );
  });

  it('refuses a schema keyword it does not know', () => {
    const schema = JSON.stringify({
      $defs: { A: { description: 'is a.', type: 'string', minLength: 1 } },
    });
    expect(() => generate(schema)).toThrow(/minLength/);
  });

  it('refuses a type it does not know', () => {
    const schema = JSON.stringify({ $defs: { A: { description: 'is a.', type: 'number' } } });
    expect(() => generate(schema)).toThrow(/number/);
  });
});

describe('licence keys', () => {
  it('a licence that is not a trial counts for 14 days after its expiry', () => {
    const keys: unknown = JSON.parse(read('../licence-keys.json'));
    expect(keys).toMatchObject({ gracePeriodMs: 14 * 24 * 60 * 60 * 1000 });
  });
});
