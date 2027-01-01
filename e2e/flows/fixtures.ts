// Shared fixture of every flow. It makes these assertions for every test, in every browser context
// and page the test uses, without the test having to ask:
//   1. no console error, uncaught page error or CSP violation happened (the only exceptions are
//      the narrow, named ones below, or the refusals a flow declares with `excuseRefusal`);
//   2. every response the browser received is scanned, or listed as not scanned with a reason, or
//      fails the test (guard.ts has the state machine): no sign-in link code (`ll_...`) in any
//      response URL, header or body, an API token (`sk_...`) only in the body of the answer that
//      created it, and no registered secret (`guard.secret`) in any response of the test, also one
//      received before it was registered, except the one response declared to carry it;
//   3. a secret the UI showed once is gone after its dialog closed: not in the DOM, not in
//      localStorage or sessionStorage (`guard.secretGone`).
// The guard owns page creation: the page of the test, and every other page or context, exists only
// after its capture is attached and acknowledged (`guard.newPage`, `guard.newTab`). The checks are
// proved to fire by 00-guard-selftest.spec.ts.
import {
  test as base,
  expect,
  type APIRequestContext,
  type BrowserContext,
  type Locator,
  type Page,
} from '@playwright/test';
import { strings } from '../../apps/web/src/strings.ts';
import { getStacks } from './control.ts';
import {
  answersRead,
  attachOrFail,
  attachPage,
  newWatched,
  pageId,
  registerSecret,
  verdict,
  watchedOf,
  watchPlaywrightResponses,
  type BodyRead,
  type CarriedBy,
  type ExcusedRefusal,
  type Verdict,
  type Watched,
} from './guard.ts';

export { expect, strings };
export { answersRead } from './guard.ts';
export { control, getStacks, newPerson } from './control.ts';

/**
 * Chromium writes "Failed to load resource: the server responded with a status of <n> (...)" to
 * the console, as an error, for every fetch that is answered with a 4xx or 5xx, whatever the page
 * does with it. That is the browser's network log, not an error of the page, so a flow that makes
 * the server refuse a request on purpose names the exact status and path it excuses (and why).
 * Anything else, including the same message for another status or path, stays a failure.
 */
const RESOURCE_ERROR = /^Failed to load resource: the server responded with a status of (\d+) /;

/**
 * Console messages excused for pages of the same-site stack (gateway.compat.test), whatever the
 * test: that stack is served over plain http under a name that is not localhost, which Chromium
 * treats as an untrustworthy origin and says so for the Cross-Origin-Opener-Policy header the
 * server sends. Real deployments are https. The text and the host are matched exactly.
 */
const untrustworthyOrigin =
  /^The Cross-Origin-Opener-Policy header has been ignored, because the URL's origin was untrustworthy\./;
const compatTestHost = /^[a-z]+\.compat\.test$/;

function isExcused(
  excused: ExcusedRefusal[],
  text: string,
  url: string,
  page: Page | null,
): boolean {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return false;
  }
  if (untrustworthyOrigin.test(text) && compatTestHost.test(parsed.hostname)) return true;
  const status = RESOURCE_ERROR.exec(text)?.[1];
  if (status === undefined) return false;
  return excused.some(
    (e) =>
      e.status === Number(status) &&
      e.path.test(parsed.pathname) &&
      (e.page === undefined || e.page === page),
  );
}

declare global {
  interface Window {
    e2eReport?: (kind: string, detail: string) => void;
  }
}

/** Listeners and bindings of a context. Its pages are captured by `attachPage`. */
async function watchContext(context: BrowserContext, w: Watched): Promise<void> {
  context.on('console', (m) => {
    if (m.type() !== 'error') return;
    const text = m.text();
    if (isExcused(w.excused, text, m.location().url, m.page())) return;
    w.problems.push(`console.error: ${text} (${m.location().url})`);
  });
  context.on('weberror', (e) => w.problems.push(`page error: ${e.error().message}`));
  watchPlaywrightResponses(context, w);
  // A page the guard did not create (one the app opened itself): captured as soon as it appears; a
  // response it received before that is caught by the cross-check at the verdict.
  context.on('page', (page) => {
    void attachPage(context, page, w).catch(() => undefined); // reported at the verdict
  });
  await context.exposeFunction('e2eReport', (kind: string, detail: string) => {
    w.problems.push(`${kind}: ${detail}`);
  });
  await context.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => {
      window.e2eReport?.(
        'CSP violation',
        `${e.effectiveDirective} blocked ${e.blockedURI} at ${e.sourceFile}`,
      );
    });
  });
}

export interface Guard {
  /**
   * This flow makes the server refuse requests on purpose: the browser's console line about a
   * response with `status` for a path matching `path` is not a failure. `why` is the reason;
   * `page` limits it to the messages of that page.
   */
  excuseRefusal: (status: number, path: RegExp, why: string, page?: Page) => void;
  /**
   * A response body that is lost by design to the new document it causes (the Connect button's
   * answer carries the provider's address and the page leaves at once): it is still listed, but the
   * `/api/` body of exactly this page, method and path does not fail the test for being lost while
   * a secret is registered. It excuses only a loss to a new document: not a closed page, not an
   * unreadable or uncaptured response.
   */
  allowLostBody: (page: Page, method: string, path: RegExp, why: string) => void;
  /** A page in a context of its own (another person), captured before it is returned. */
  newPage: () => Promise<Page>;
  /** Another tab in the context of `page`, captured before it is returned. */
  newTab: (page: Page) => Promise<Page>;
  /**
   * Registers a secret: every response of the test (also those received before this call) is
   * scanned for `value` in its URL, headers and body, and an `/api/` body lost in the test fails it.
   * `carriedBy` names the one response whose body legitimately carries it (a token's creating
   * answer): page + method + exact path, exempt at most once.
   */
  secret: (value: string, label: string, carriedBy?: CarriedBy) => void;
  /**
   * Call right after the dialog that showed `value` closed: checks the DOM and the storages of
   * `page` at once (and registers the secret if it is not yet). `label` names it in failures.
   */
  secretGone: (page: Page, value: string, label: string) => Promise<void>;
  /** What the guard would report now (the fixture's teardown asserts it is empty). */
  problems: () => Promise<string[]>;
  /** The responses not scanned, with the reason, one line each. */
  notScanned: () => Promise<string[]>;
  /** The end-of-test verdict (captures, reads in flight, cross-check) with a short grace period. */
  settle: (graceMs: number) => Promise<Verdict>;
  /** Forgets everything seen so far: for the guard's own self-test, after it asserted a verdict. */
  reset: () => void;
  /** Self-test hook: pretends Playwright saw a response on `page` that no record exists for. */
  injectUncaptured: (page: Page, method: string, url: string, status: number) => void;
  /** Self-test hook: replaces how bodies are asked for (to produce a failure at a chosen moment). */
  replaceBodyRead: (read: BodyRead) => void;
}

export const test = base.extend<{ guard: Guard }>({
  guard: [
    async ({ page, browser }, use, testInfo) => {
      const stacks = await getStacks();
      const w = newWatched(
        [
          {
            status: 401,
            path: /^\/api\/auth\/me$/,
            why: 'the session probe of a signed-out visitor',
          },
        ],
        Object.values(stacks).map((s) => new URL(s.baseURL).origin),
      );
      const extra: BrowserContext[] = [];
      const defaultRead = w.readBody;
      const context = page.context();
      // The page of the test exists already but has done nothing: listeners first, then its
      // capture, acknowledged, before the test gets it.
      await watchContext(context, w);
      await attachOrFail(context, page, w, 'the page of the test');
      const guard: Guard = {
        excuseRefusal(status, path, why, forPage) {
          w.excused.push({ status, path, why, page: forPage });
        },
        allowLostBody(forPage, method, path, why) {
          w.allowedLosses.push({ page: forPage, method, path, why });
        },
        async newPage() {
          const c = await browser.newContext();
          await watchContext(c, w);
          extra.push(c);
          const p = await c.newPage();
          await attachOrFail(c, p, w, 'a page in a new context');
          return p;
        },
        async newTab(of) {
          const c = of.context();
          const p = await c.newPage();
          await attachOrFail(c, p, w, 'a new tab');
          return p;
        },
        secret(value, label, carriedBy) {
          registerSecret(w, value, label, carriedBy);
        },
        async secretGone(forPage, value, label) {
          expect(value.length, `${label}: the secret to look for is empty`).toBeGreaterThan(8);
          const dom = await forPage.evaluate(() => {
            const fields = [...document.querySelectorAll('input, textarea')].map((f) =>
              f instanceof HTMLInputElement || f instanceof HTMLTextAreaElement ? f.value : '',
            );
            let local = '';
            let session = '';
            try {
              local = JSON.stringify(Object.entries(window.localStorage));
              session = JSON.stringify(Object.entries(window.sessionStorage));
            } catch {
              // storage unavailable: nothing stored there
            }
            return { html: document.documentElement.outerHTML, fields, local, session };
          });
          const places = {
            'the DOM': dom.html,
            'a form field': dom.fields.join('\n'),
            localStorage: dom.local,
            sessionStorage: dom.session,
            'page.content()': await forPage.content(),
          };
          // Compared here: a matcher that is given the text prints it, with the secret, when it fails.
          const found = Object.entries(places).flatMap(([place, text]) =>
            text.includes(value) ? [place] : [],
          );
          expect(found, `where ${label} still is`).toEqual([]);
          if (!w.secrets.some((s) => s.value === value)) registerSecret(w, value, label);
        },
        problems: async () => (await verdict(w, false)).problems,
        notScanned: async () => (await verdict(w, false)).notScanned,
        settle: (graceMs) => verdict(w, true, graceMs),
        reset() {
          w.problems.length = 0;
          w.records.length = 0;
          w.extraHeaders.length = 0;
          w.seenByPlaywright.length = 0;
          w.secrets.length = 0;
          w.allowedLosses.length = 0;
          w.readBody = defaultRead;
        },
        injectUncaptured(forPage, method, url, status) {
          w.seenByPlaywright.push({
            page: pageId(w, forPage),
            key: `${method} ${url}`,
            text: `${method} ${url} -> ${status}`,
          });
        },
        replaceBodyRead(read) {
          w.readBody = read;
        },
      };
      await use(guard);

      const { problems, notScanned } = await verdict(w, true);
      const counts = new Map<string, number>();
      for (const line of notScanned) counts.set(line, (counts.get(line) ?? 0) + 1);
      for (const [line, n] of counts) {
        // Not silent: what the guard did not scan is printed and attached to the test.
        const text = n === 1 ? line : `${line} (x${n})`;
        console.log(`[guard] ${testInfo.titlePath.at(-1) ?? ''}: not scanned: ${text}`);
        testInfo.annotations.push({ type: 'not-scanned', description: text });
      }
      await Promise.all(extra.map((c) => c.close()));
      expect(
        problems,
        'console errors, CSP violations, leaked secrets and unscanned responses',
      ).toEqual([]);
    },
    { auto: true },
  ],
});

/**
 * Does what makes `page` leave its document (a link to another site, "back"), once the answers it
 * asked for are read: a new document drops a body that is still being read.
 */
export async function leave(page: Page, act: () => Promise<unknown>): Promise<void> {
  await answersRead(page);
  await act();
}

/** `page.goto` of the flows. */
export const openDocument = (page: Page, url: string) => leave(page, () => page.goto(url));

/** `page.reload` of the flows. */
export const reloadDocument = (page: Page) => leave(page, () => page.reload());

/** `page.goBack` of the flows. */
export const backDocument = (page: Page) => leave(page, () => page.goBack());

const accountButton = (page: Page) =>
  page.getByRole('banner').getByRole('button', { name: strings.nav.account('') });

/** The page is a signed-in one: the bar is there, with the person's own button. */
export async function shellReady(page: Page): Promise<void> {
  await expect(accountButton(page)).toBeVisible();
}

/** Opens the panel under the person's name, which also shows the gateway's version. */
export async function openAccount(page: Page): Promise<Locator> {
  await accountButton(page).click();
  const panel = page.getByRole('dialog');
  await expect(panel.getByText(/^v\d+\.\d+\.\d+/)).toBeVisible();
  return panel;
}

export async function closeAccount(page: Page): Promise<void> {
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog')).toHaveCount(0);
}

const { nav } = strings;

/**
 * Where a person finds each page: the mode, the section and its pages, the first of which the section
 * opens. Written out and not read from the app: a page that moved must be moved here too.
 */
const MENU: Record<keyof typeof nav.modes, Record<string, string[]>> = {
  work: {
    [nav.home]: [nav.home],
    [nav.tools]: [nav.tools],
    [nav.library]: [nav.skills, nav.subagents, nav.folders, nav.mySkills],
    [nav.reviews]: [nav.reviews],
    [nav.agents]: [nav.agents],
  },
  manage: {
    [nav.overview]: [nav.overview],
    [nav.servers]: [nav.servers],
    [nav.people]: [nav.users, nav.serviceAccounts, nav.groups],
    [nav.teamSkills]: [nav.teamSkills],
    [nav.activity]: [nav.calls, nav.audit],
  },
};

/** The switch between My work and Manage: administrators only. */
export const modeSwitch = (page: Page) =>
  page.getByRole('banner').getByRole('group', { name: nav.mode });

/** A section in the bar; its name may go on with a number ("Tools, 2 to sign in again"). */
const sectionLink = (page: Page, section: string) =>
  page.getByRole('banner').getByRole('link', { name: new RegExp(`^${section}(,|$)`) });

function placeOf(label: string) {
  for (const mode of ['work', 'manage'] as const) {
    for (const [section, pages] of Object.entries(MENU[mode])) {
      if (pages.includes(label)) return { mode, section, first: pages[0] === label };
    }
  }
  throw new Error(`no page named "${label}" in the menu`);
}

/** Goes to a page through the menu, as a person does: the mode, the section, the page. */
export async function openPage(page: Page, label: string): Promise<void> {
  const { mode, section, first } = placeOf(label);
  await shellReady(page);
  // A member has no switch and is always in My work.
  if (mode === 'manage' || (await modeSwitch(page).isVisible())) {
    const choice = modeSwitch(page).getByRole('button', { name: nav.modes[mode], exact: true });
    if ((await choice.getAttribute('aria-pressed')) !== 'true') await choice.click();
  }
  await sectionLink(page, section).click();
  if (first) return;
  const row = page.getByRole('navigation', { name: section, exact: true });
  await row.getByRole('link', { name: label, exact: true }).click();
}

/**
 * A service on the Tools page. The list has pages, so it is searched for; that leaves the search in
 * the address. A service found by its slug stays closed.
 */
export async function findService(
  page: Page,
  server: { slug: string; name: string },
): Promise<Locator> {
  await page.getByRole('searchbox', { name: strings.catalog.search }).fill(server.slug);
  const row = page.getByRole('article', { name: server.name, exact: true });
  await expect(row).toBeVisible();
  return row;
}

/** Opens the list of tools of a service found before: the row says how many there are. */
export async function openTools(service: Locator, count: number): Promise<void> {
  const number = service.getByRole('button', { expanded: false });
  await expect(number).toHaveText(strings.catalog.tools(count));
  await number.click();
  await expect(service.getByRole('listitem')).toHaveCount(count);
}

/**
 * Where the server sent the browser on `/connections`, with the parameters: the page moves on to
 * /catalog at once, so the address bar shows only the end of the way.
 */
export function watchReturns(page: Page): string[] {
  const seen: string[] = [];
  page.on('request', (r) => {
    const { pathname, search } = new URL(r.url());
    if (r.isNavigationRequest() && pathname === '/connections') seen.push(pathname + search);
  });
  return seen;
}

/**
 * Home, with the answer of every part it shows: its title is a headline then, whichever it is, and
 * nothing failed. Without services the statistics show nothing while they load, so they are not
 * waited for. A person with services whose agents have never made a call has the guide here, which
 * comes only when all of its answers are there; `leaveGuide` goes on to the ordinary page.
 */
export async function homeReady(page: Page): Promise<void> {
  const { home, common } = strings;
  const content = page.getByRole('group', { name: home.title, exact: true });
  const headline = content.getByRole('heading', { level: 1 });
  await expect(headline).toBeVisible();
  await expect(headline).not.toHaveText(home.title);
  await expect(content.getByText(common.loading)).toHaveCount(0);
  await expect(content.getByRole('alert')).toHaveCount(0);
}

/** The guide of a person whose agents have never made a call is left for the ordinary Home. */
export async function leaveGuide(page: Page): Promise<void> {
  const { guide, headings } = strings.home;
  await page.getByRole('button', { name: guide.skip }).click();
  await expect(page.getByRole('button', { name: headings.goOn })).toBeVisible();
  await homeReady(page);
}

/**
 * Signs `page` in with a link through the confirmation card, as a person does. Ends on Home, at `/`.
 * The link's code is a secret from the moment it is used: it must not come back in any response.
 */
export async function signInWith(page: Page, link: string): Promise<void> {
  const w = watchedOf(page);
  const code = link.split('#link=')[1];
  if (w !== undefined && code !== undefined) registerSecret(w, code, 'the sign-in link code');
  await openDocument(page, link);
  await page.getByRole('button', { name: strings.login.switchConfirm }).click();
  await homeReady(page);
  await expect(page).toHaveURL((url) => url.pathname === '/');
  await openAccount(page); // shows the version
  await closeAccount(page);
}

/**
 * A field has this value. For one that may show a secret: `toHaveValue` prints what it finds
 * instead, this says only whether it was the same.
 */
export const expectSecretly = (field: Locator, value: string, label: string) =>
  expect.poll(async () => (await field.inputValue()) === value, label).toBe(true);

/** Creates a token on a page that lists tokens, and returns it once its dialog is closed. */
export async function createToken(
  page: Page,
  guard: Guard,
  path: RegExp,
  name: string,
  days?: number,
): Promise<string> {
  const { tokens: t } = strings;
  // My agents and the page of a service account call it differently.
  await page
    .getByRole('button', { name: t.own.create })
    .or(page.getByRole('button', { name: t.create }))
    .click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: t.name }).fill(name);
  if (days !== undefined) await dialog.getByLabel(t.days).fill(String(days));
  const answer = page.waitForResponse(
    (r) => r.request().method() === 'POST' && path.test(new URL(r.url()).pathname),
  );
  await dialog.getByRole('button', { name: t.submit }).click();
  const created = new URL((await answer).url()).pathname;
  return closeToken(page, guard, created, name);
}

/** Reads the token a dialog shows once, the answer of `POST path`, and closes the dialog. */
export async function closeToken(
  page: Page,
  guard: Guard,
  path: string,
  name: string,
): Promise<string> {
  const { tokens: t } = strings;
  const dialog = page.getByRole('dialog');
  const token = await dialog.getByRole('textbox', { name: t.token, exact: true }).inputValue();
  guard.secret(token, `the token ${name}`, { page, method: 'POST', path });
  await expect(
    page.getByRole('row', { name: new RegExp(name), includeHidden: true }).first(),
  ).toBeVisible();
  await dialog.getByRole('button', { name: t.done }).click();
  await expect(dialog).toBeHidden();
  await guard.secretGone(page, token, `the token ${name}`);
  return token;
}

/** One request to /mcp with a bearer, from outside the browser, as an agent makes it. */
const mcp = (
  request: APIRequestContext,
  gateway: string,
  bearer: string,
  message: { method: string; params?: unknown },
) =>
  request.post(`${gateway}/mcp`, {
    headers: {
      Authorization: `Bearer ${bearer}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
    },
    data: { jsonrpc: '2.0', id: 1, ...message },
  });

/** `tools/list`: the agent has come, and has called nothing. */
export const toolsList = (request: APIRequestContext, gateway: string, bearer: string) =>
  mcp(request, gateway, bearer, { method: 'tools/list' });

/** A call of a tool of a service (`slug.tool`). */
export const callTool = (
  request: APIRequestContext,
  gateway: string,
  bearer: string,
  tool: string,
  args: Record<string, unknown> = {},
) =>
  mcp(request, gateway, bearer, {
    method: 'tools/call',
    params: { name: 'call_tool', arguments: { tool, arguments: args } },
  });

/** Whether the agent finds the server in `list_servers`: its owner may use it. */
export async function agentHas(
  request: APIRequestContext,
  gateway: string,
  bearer: string,
  slug: string,
): Promise<boolean> {
  const answer = await mcp(request, gateway, bearer, {
    method: 'tools/call',
    params: { name: 'list_servers', arguments: {} },
  });
  expect(answer.status()).toBe(200);
  const text = await answer.text();
  // A list, not an error: without a server in it, that says something.
  expect(text).toContain('"structuredContent":{"servers":[');
  return text.includes(`"slug":"${slug}"`);
}

/** The slugs of the skills the agent gets by itself: its owner's set, as `skills/list` has it. */
export async function agentSkills(
  request: APIRequestContext,
  gateway: string,
  bearer: string,
): Promise<string[]> {
  const answer = await mcp(request, gateway, bearer, { method: 'skills/list', params: {} });
  expect(answer.status()).toBe(200);
  const text = await answer.text();
  // A list, not an error: an empty one says something.
  expect(text).toContain('"skills":[');
  // Each is named by its SKILL.md, once as the skill and once among its files.
  const uris = text.matchAll(/"uri":"skill:\/\/[^"/]+\/([^"/]+)\/SKILL\.md"/g);
  return [...new Set(Array.from(uris, ([, slug]) => slug!))].toSorted();
}

/** What `get_skill` gives the agent of one skill, as it came over the wire. */
export async function agentReads(
  request: APIRequestContext,
  gateway: string,
  bearer: string,
  slug: string,
): Promise<string> {
  const answer = await mcp(request, gateway, bearer, {
    method: 'tools/call',
    params: { name: 'get_skill', arguments: { slug } },
  });
  expect(answer.status()).toBe(200);
  const text = await answer.text();
  // The skill, not an error.
  expect(text).toContain(`name: ${slug}`);
  return text;
}

/** One JSON request of the page's own session; the answer's `id`, where it has one. */
export const send = (page: Page, method: string, path: string, body: object): Promise<string> =>
  page.evaluate(
    async (r) => {
      const res = await fetch(r.path, {
        method: r.method,
        body: JSON.stringify(r.body),
        headers: { 'content-type': 'application/json' },
      });
      const text = await res.text();
      if (!res.ok) throw new Error(`${r.method} ${r.path}: ${res.status} ${text}`);
      const made: { id?: string } = text === '' ? {} : JSON.parse(text);
      return made.id ?? '';
    },
    { method, path, body },
  );

/** A group of the gateway with one person in it, made by the page's own session. */
export async function createGroup(page: Page, name: string, member: string): Promise<void> {
  const userId = await page.evaluate(async (who) => {
    const people: { id: string; name: string }[] = await (await fetch('/api/users')).json();
    return people.find((p) => p.name === who)?.id;
  }, member);
  const group = await send(page, 'POST', '/api/groups', { name });
  await send(page, 'PUT', `/api/groups/${group}/members`, { userIds: [userId] });
}

/** A published skill of one file, made by the page's own session. */
export const createSkill = (page: Page, folder: string, slug: string): Promise<void> =>
  page.evaluate(
    async (skill) => {
      const form = new FormData();
      form.set('slug', skill.slug);
      form.set('folder', skill.folder);
      const md = `---\nname: ${skill.slug}\ndescription: a flow skill\n---\nbody\n`;
      form.append('SKILL.md', new Blob([md]), 'SKILL.md');
      const res = await fetch('/api/artifacts/skill', { method: 'POST', body: form });
      const text = await res.text();
      if (!res.ok) throw new Error(`the skill: ${res.status} ${text}`);
    },
    { slug, folder },
  );
