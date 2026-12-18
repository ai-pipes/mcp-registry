// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The sandbox engine against the stubs the Go generator emits (ee/modules/codemode/domain/typegen):
// it must run the right scripts and refuse the wrong ones before any host function is called.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { Monty, MontyTypingError } from '@pydantic/monty';
import type { MontySession } from '@pydantic/monty';
import { afterAll, beforeAll, describe, expect, it } from 'vite-plus/test';

const testdata = new URL('../../modules/codemode/domain/typegen/testdata/', import.meta.url);
const stubs = (name: string): string =>
  readFileSync(fileURLToPath(new URL(`${name}.golden.pyi`, testdata)), 'utf8');

type Pool = Awaited<ReturnType<typeof Monty.create>>;
let pool: Pool;
beforeAll(async () => {
  pool = await Monty.create();
});
afterAll(async () => {
  await pool[Symbol.asyncDispose]();
});

const checkout = (typeCheckStubs: string): Promise<MontySession> =>
  pool.checkout({
    typeCheck: true,
    typeCheckStubs,
    typeCheckFormat: 'concise',
    limits: { maxMemory: 64 << 20, maxFeedDurationSecs: 5 },
  });

const keywords = (last: unknown): Record<string, unknown> =>
  typeof last === 'object' && last !== null ? Object.fromEntries(Object.entries(last)) : {};

type Answer = (name: string, kwargs: Record<string, unknown>) => unknown;

// Runs a script and reports what happened and how many host functions it reached.
async function run(typeStubs: string, names: string[], script: string, answer: Answer) {
  const session = await checkout(typeStubs);
  let calls = 0;
  // The host gets keyword arguments as the last argument.
  const externalLookup = Object.fromEntries(
    names.map((name) => [
      name,
      (...args: unknown[]) => {
        calls++;
        return answer(name, keywords(args.at(-1)));
      },
    ]),
  );
  try {
    const value = await session.feedRun(`${script}\nresult\n`, { externalLookup });
    return { outcome: 'ran' as const, value, calls };
  } catch (e) {
    const message = e instanceof Error ? e.message : String(e);
    return {
      outcome: e instanceof MontyTypingError ? ('refused' as const) : ('failed' as const),
      message,
      calls,
    };
  } finally {
    // A pool has a few workers; a session that stays open holds one.
    await session.close();
  }
}

describe.each(['plain', 'variants', 'paging', 'nested'])('%s stubs', (name) => {
  it('are accepted by a type-checking session', async () => {
    const r = await run(stubs(name), [], 'result = 1', () => null);
    expect(r).toMatchObject({ outcome: 'ran', value: 1, calls: 0 });
  });
});

const a = 'owner="a", repo="b"';
const pull = { number: 1, title: 't', merged: true };
const file = { filename: 'f', additions: 1 };
const listing = [
  { number: 1, title: 't' },
  { number: 2, title: 'u' },
];
const read = (m: string) => `gitea_pull_request_read(${a}, index=1, method="${m}")`;

// A fake tool host for variants.golden.pyi and paging.golden.pyi.
const answer: Answer = (name, kwargs) => {
  if (name === 'gitea_pull_request_read') {
    return kwargs.method === 'get' ? pull : [file];
  }
  if (name === 'gitea_list_pull_requests') {
    return (kwargs.page ?? 1) === 1 ? listing : [];
  }
  if (name === 'gitea_list_pull_requests_all') {
    return listing;
  }
  return {};
};

const variantsNames = ['gitea_pull_request_read'];
const pagingNames = [
  'gitea_list_pull_requests',
  'gitea_list_pull_requests_all',
  'gitea_pull_request_read',
  'gitea_pull_request_read_all',
  'youtrack_search_issues',
  'youtrack_search_issues_all',
];

describe('scripts that match the types', () => {
  const L = `prs = gitea_list_pull_requests(${a})\n`;
  const good: Record<string, { stubs: string; names: string[]; script: string }> = {
    list: {
      stubs: 'paging',
      names: pagingNames,
      script: `${L}result = [p["title"] for p in prs]`,
    },
    'variant chosen by method': {
      stubs: 'variants',
      names: variantsNames,
      script: `result = [f["filename"] for f in ${read('get_files')}]`,
    },
    'the other variant': {
      stubs: 'variants',
      names: variantsNames,
      script: `result = ${read('get')}["merged"]`,
    },
    'repo from a variable': {
      stubs: 'paging',
      names: pagingNames,
      script: `full = "a/b"\nowner, repo = full.split("/")\nresult = len(gitea_list_pull_requests(owner=owner, repo=repo))`,
    },
    'enum from a loop': {
      stubs: 'paging',
      names: pagingNames,
      script: `result = [len(gitea_list_pull_requests(${a}, state=s)) for s in ["open", "closed"]]`,
    },
    'paging loop': {
      stubs: 'paging',
      names: pagingNames,
      script: `n = 0\npage = 1\nwhile page < 4:\n    got = gitea_list_pull_requests(${a}, state="all", page=page)\n    n += len(got)\n    page += 1\nresult = n`,
    },
    'all-pages variant': {
      stubs: 'paging',
      names: pagingNames,
      script: `result = len(gitea_list_pull_requests_all(${a}))`,
    },
    'dict of counters': {
      stubs: 'paging',
      names: pagingNames,
      script: `${L}seen = {}\nfor p in prs:\n    seen[p["title"]] = seen.get(p["title"], 0) + 1\nresult = seen`,
    },
    'helper without annotations': {
      stubs: 'paging',
      names: pagingNames,
      script: `def titles(items):\n    return [x["title"] for x in items]\n${L}result = titles(prs)`,
    },
  };

  it.each(Object.entries(good))('%s', async (_name, c) => {
    const r = await run(stubs(c.stubs), c.names, c.script, answer);
    expect(r, JSON.stringify(r)).toMatchObject({ outcome: 'ran' });
    expect(r.calls).toBeGreaterThan(0);
  });
});

describe('scripts that contradict the types are refused before any call', () => {
  const L = `prs = gitea_list_pull_requests(${a})\n`;
  const bad: Record<string, { stubs: string; names: string[]; script: string }> = {
    'unknown field': {
      stubs: 'paging',
      names: pagingNames,
      script: `${L}result = [p["merged_by_login"] for p in prs]`,
    },
    'list used as a dict': {
      stubs: 'paging',
      names: pagingNames,
      script: `${L}result = prs["pull_requests"]`,
    },
    'field of another variant': {
      stubs: 'variants',
      names: variantsNames,
      script: `result = ${read('get')}["filename"]`,
    },
    'unknown function': {
      stubs: 'paging',
      names: pagingNames,
      script: `result = gitea_list_prs(${a})`,
    },
    'missing argument': {
      stubs: 'paging',
      names: pagingNames,
      script: 'result = gitea_list_pull_requests(owner="a")',
    },
    'wrong enum value': {
      stubs: 'paging',
      names: pagingNames,
      script: `result = gitea_list_pull_requests(${a}, state="merged")`,
    },
    'unchecked object': {
      stubs: 'plain',
      names: ['gitea_get_me'],
      script: 'result = gitea_get_me()["items"]',
    },
    'page passed to the all-pages function': {
      stubs: 'paging',
      names: pagingNames,
      script: `result = gitea_list_pull_requests_all(${a}, page=2)`,
    },
  };

  it.each(Object.entries(bad))('%s', async (_name, c) => {
    const r = await run(stubs(c.stubs), c.names, c.script, answer);
    expect(r, JSON.stringify(r)).toMatchObject({ outcome: 'refused', calls: 0 });
  });
});
