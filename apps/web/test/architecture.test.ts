import { execFileSync } from 'node:child_process';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { cruise } from 'dependency-cruiser';
import extractDepcruiseConfig from 'dependency-cruiser/config-utl/extract-depcruise-config';
import extractWebpackResolveConfig from 'dependency-cruiser/config-utl/extract-webpack-resolve-config';
import { describe, expect, it } from 'vite-plus/test';

// The rules of .dependency-cruiser.cjs (`pnpm arch`) cover the TypeScript that remains: the web UI
// and the REST contracts. The server's architecture rules are Go's (.go-arch-lint.yml, depguard,
// internal/archtest). Run from the repository root (the `arch` test project).
const ruleSet = await extractDepcruiseConfig('./.dependency-cruiser.cjs');
// The CLI reads `options.webpackConfig` itself; through the API the resolve options are passed
// explicitly, so the web app's `@/` alias resolves.
const { alias } = await extractWebpackResolveConfig('./.dependency-cruiser.resolve.cjs');

const FIXTURES = 'apps/web/test/architecture/fixtures';

async function violationsIn(dir: string, baseDir?: string) {
  const result = await cruise(
    [dir],
    { ruleSet, validate: true, tsPreCompilationDeps: true, ...(baseDir ? { baseDir } : {}) },
    { alias },
  );
  if (typeof result.output === 'string') throw new Error('unexpected string output');
  return result.output.summary.violations;
}

/** Violations of one rule in a fixture directory. */
async function ruleViolations(fixture: string, rule: string) {
  return (await violationsIn(`${FIXTURES}/${fixture}`)).filter((v) => v.rule.name === rule);
}

/**
 * Every dependency-cruiser rule must have a fixture that breaks it: a rule without a failing
 * fixture proves nothing. `from`/`to` are path fragments of the violating edge.
 */
const BREAKS: {
  rule: string;
  title: string;
  fixture: string;
  from: string;
  to: string;
}[] = [
  {
    rule: 'no-radix',
    title: 'importing Radix',
    fixture: 'radix',
    from: 'fixtures/radix/a.ts',
    to: 'radix-ui',
  },
  {
    rule: 'api-no-ui',
    title: 'the web api client importing UI components',
    fixture: 'api-ui',
    from: 'apps/web/src/api/a.ts',
    to: 'apps/web/src/components/b.ts',
  },
  {
    rule: 'no-circular',
    title: 'a dependency cycle',
    fixture: 'circular',
    from: 'circular/a.ts',
    to: 'circular/b.ts',
  },
];

/**
 * `web-only-web-and-contracts` anchors on repository-relative paths (`^apps/web/src`), so its
 * fixtures are cruised with their own directory as the base: inside, `apps/web/src/a.ts` is the web
 * app and `e2e/helper.ts` is outside it.
 */
async function reachViolations(fixture: string, rule = 'web-only-web-and-contracts') {
  const dir = `${FIXTURES}/${fixture}`;
  const found = await violationsIn('.', dir);
  return found.filter((v) => v.rule.name === rule);
}

/** The header of every code file under apps/web/src/ee (the same text as the Go `EEHeader`). */
const EE_HEADER =
  '// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).';

/** Code files (.ts, .tsx) under `dir` whose first line is not the enterprise header; LICENSE is no code. */
function filesWithoutEEHeader(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = join(dir, e.name);
    if (e.isDirectory()) return filesWithoutEEHeader(path);
    if (!/\.tsx?$/.test(e.name)) return [];
    return readFileSync(path, 'utf8').split('\n')[0] === EE_HEADER ? [] : [path];
  });
}

function distCheck(edition: string, dir: string): number {
  try {
    execFileSync('node', ['scripts/check-edition-dist.mjs', edition, dir], { stdio: 'pipe' });
    return 0;
  } catch (e) {
    return typeof e === 'object' && e !== null && 'status' in e ? Number(e.status) : -1;
  }
}

describe('architecture rules', () => {
  it('core-no-ee rejects the web app importing src/ee', async () => {
    const found = await reachViolations('core-imports-ee', 'core-no-ee');
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({ from: 'apps/web/src/a.ts', to: 'apps/web/src/ee/x.ts' });
  });

  it('core-no-ee accepts src/ee importing the core', async () => {
    expect(await reachViolations('core-imports-ee-ok', 'core-no-ee')).toEqual([]);
  });

  it('a file under src/ee without the licence header is reported', () => {
    expect(filesWithoutEEHeader(`${FIXTURES}/ee-file-without-header`)).toEqual([
      `${FIXTURES}/ee-file-without-header/src/ee/x.ts`,
    ]);
  });

  it('files with the header pass, and LICENSE is exempt', () => {
    expect(filesWithoutEEHeader(`${FIXTURES}/ee-file-with-header`)).toEqual([]);
  });

  it('every real file under src/ee carries the header, and the directory has its LICENSE', () => {
    expect(filesWithoutEEHeader('apps/web/src/ee')).toEqual([]);
    expect(readFileSync('apps/web/src/ee/LICENSE', 'utf8')).toContain('ee/LICENSE');
  });

  it('the dist check refuses an edition mix-up in both directions', () => {
    expect(distCheck('core', `${FIXTURES}/built-ee`)).toBe(1);
    expect(distCheck('ee', `${FIXTURES}/built-ee`)).toBe(0);
    expect(distCheck('core', `${FIXTURES}/built-core`)).toBe(0);
    expect(distCheck('ee', `${FIXTURES}/built-core`)).toBe(1);
    // Either marker alone is enough to refuse a core build and not enough to accept an ee one.
    expect(distCheck('core', `${FIXTURES}/built-ee-half`)).toBe(1);
    expect(distCheck('core', `${FIXTURES}/built-core-half`)).toBe(1);
    expect(distCheck('ee', `${FIXTURES}/built-ee-half`)).toBe(1);
    expect(distCheck('ee', `${FIXTURES}/built-core-half`)).toBe(1);
  });

  it('web-only-web-and-contracts rejects the web app importing a file outside it', async () => {
    const found = await reachViolations('web-reach');
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({ from: 'apps/web/src/a.ts', to: 'e2e/helper.ts' });
  });

  it('web-only-web-and-contracts accepts the web app, the contracts and node_modules', async () => {
    expect(await reachViolations('web-reach-ok')).toEqual([]);
  });

  it.each(BREAKS)('$rule rejects $title', async ({ rule, fixture, from, to }) => {
    const found = await ruleViolations(fixture, rule);
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({
      from: expect.stringContaining(from),
      to: expect.stringContaining(to),
    });
  });

  it('every rule of .dependency-cruiser.cjs has at least one failing fixture', () => {
    const covered = new Set([
      ...BREAKS.map((b) => b.rule),
      'web-only-web-and-contracts',
      'core-no-ee',
    ]);
    const rules = (ruleSet.forbidden ?? []).flatMap((r) => (r.name === undefined ? [] : [r.name]));
    expect(rules.filter((name) => !covered.has(name))).toEqual([]);
  });

  it('accepts the real web source tree', async () => {
    expect(await violationsIn('apps/web/src')).toEqual([]);
  });

  it('accepts the real contracts source tree', async () => {
    expect(await violationsIn('packages/contracts/src')).toEqual([]);
  });
});
