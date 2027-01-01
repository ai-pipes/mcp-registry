import type {
  CatalogServer,
  ConnectionSummary,
  FolderView,
  OAuthGrantSummary,
  ReviewItem,
  SkillSetEntry,
  TokenSummary,
  UsageResponse,
} from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, onTestFinished } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { routes } from '@/app/routes.tsx';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import {
  artifactSummary,
  folderView,
  reviewItem,
  serverView,
  skillSetEntry,
  versionView,
} from '../../test/fixtures.ts';
import { errorResponse, problemHandlers, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { HomePage } from './HomePage.tsx';

const HOUR = 60 * 60 * 1000;
/** `n` days and an hour from now, so that it stays `n` whole days while a test runs. */
const inDays = (n: number) => new Date(Date.now() + n * 24 * HOUR + HOUR).toISOString();

const row = (name: string, tools = 2): CatalogServer => {
  const slug = name.toLowerCase();
  return {
    slug,
    name,
    description: '',
    tools: Array.from({ length: tools }, (_, i) => ({
      ref: `${slug}.tool_${i}`,
      title: null,
      description: '',
      annotations: {},
    })),
  };
};
const connection = (
  name: string,
  status: ConnectionSummary['status'],
  authKind: ConnectionSummary['authKind'] = 'oauth_user',
): ConnectionSummary => ({ server: name.toLowerCase(), name, authKind, status });

const grant = (id: string, clientName: string): OAuthGrantSummary => ({
  id,
  clientName,
  clientUri: null,
  startedAt: '2026-10-01T10:00:00Z',
  lastUsedAt: '2026-10-02T10:00:00Z',
});
const token = (name: string, over: Partial<TokenSummary> = {}): TokenSummary => ({
  id: name,
  name,
  prefix: 'sk_abcd',
  createdAt: '2026-10-01T10:00:00Z',
  lastUsedAt: null,
  revokedAt: null,
  expiresAt: '2099-01-01T00:00:00Z',
  ...over,
});
const review = (n: number, over: Partial<ReviewItem> = {}): ReviewItem =>
  reviewItem({
    artifact: artifactSummary({ slug: `skill-${n}`, name: `skill-${n}`, hasPending: true }),
    pending: versionView({ id: `00000000-0000-4000-8000-${String(n).padStart(12, '0')}` }),
    ...over,
  });

const used = (
  slug: string,
  calls: number,
  over: Partial<UsageResponse['servers'][number]> = {},
) => ({ server: slug, calls, failed: 0, signIn: 0, timeout: 0, ...over });
/** From Saturday, December 5, to Friday the 11th, which is today for the server. */
const week = (
  calls: number[],
  failed: number[] = [],
  servers: UsageResponse['servers'] = [],
): UsageResponse => ({
  hasCalls: true,
  days: calls.map((n, i) => ({
    day: `2026-12-${String(i + 5).padStart(2, '0')}`,
    calls: n,
    failed: failed[i] ?? 0,
  })),
  servers,
});
const NO_CALLS = week([0, 0, 0, 0, 0, 0, 0]);

const URLS = {
  catalog: '/api/catalog',
  connections: '/api/connections',
  grants: '/api/oauth/grants',
  tokens: '/api/tokens',
  skills: '/api/skill-set',
  folders: '/api/folders',
  reviews: '/api/reviews',
  usage: '/api/usage',
};
type Name = keyof typeof URLS;
const NAMES = [
  'catalog',
  'connections',
  'grants',
  'tokens',
  'skills',
  'folders',
  'reviews',
  'usage',
] as const;
type Answer = () => Response | Promise<Response>;

const broken = () => errorResponse(500, 'internal');

interface Data {
  catalog: CatalogServer[];
  connections: ConnectionSummary[];
  grants: OAuthGrantSummary[];
  tokens: TokenSummary[];
  skills: SkillSetEntry[];
  folders: FolderView[];
  reviews: ReviewItem[];
  usage: UsageResponse;
}

let answers: Record<Name, Answer>;
let asked: Name[];
const serve = (data: Partial<Data>) => {
  for (const name of NAMES) {
    const value = data[name];
    if (value) answers[name] = () => HttpResponse.json(value);
  }
};

beforeEach(() => {
  localStorage.clear();
  asked = [];
  answers = {
    catalog: broken,
    connections: broken,
    grants: broken,
    tokens: broken,
    skills: broken,
    folders: broken,
    reviews: broken,
    usage: broken,
  };
  serve({
    catalog: [row('Jira', 5), row('Docs', 1)],
    connections: [connection('Jira', 'ready')],
    grants: [grant('g', 'Claude Code')],
    tokens: [],
    skills: [skillSetEntry()],
    folders: [folderView()],
    reviews: [],
    usage: week(
      [9, 0, 20, 30, 1, 10, 5],
      [2, 0, 1, 0, 1, 0, 0],
      [used('jira', 60), used('docs', 15)],
    ),
  });
  server.use(
    ...NAMES.map((name) =>
      http.get(URLS[name], () => {
        asked.push(name);
        return answers[name]();
      }),
    ),
  );
});

const open = ({
  role = 'member',
  retry = 0,
  gateway = problemHandlers(),
}: {
  role?: 'admin' | 'member';
  retry?: number;
  /** What an administrator's page asks for besides. */
  gateway?: ReturnType<typeof problemHandlers>;
} = {}) => {
  signIn(role);
  // A member's page has no answer to these: it must not ask.
  if (role === 'admin') server.use(...gateway);
  return renderWithApp(
    [
      {
        element: (
          <AuthProvider>
            <RequireAuth />
          </AuthProvider>
        ),
        children: [
          {
            path: '*',
            element: (
              <main>
                <HomePage />
              </main>
            ),
          },
        ],
      },
    ],
    { retry },
  );
};

const title = (name: string) => screen.findByRole('heading', { level: 1, name });
const heading = () => screen.getByRole('heading', { level: 1 });
const button = (name: string) => screen.getByRole('button', { name });
const region = (name: string) => screen.findByRole('region', { name });
const needs = () => region('Needs you');
const noNeeds = () => expect(screen.queryByRole('region', { name: 'Needs you' })).toBeNull();
const stats = () => region('Last 7 days');
const agents = () => region('Your agents');
const skills = () => region('Skills your agents get');
const page = () => screen.getByRole('group', { name: 'Home' });
/** The bold line of each row. */
const rows = (panel: HTMLElement) =>
  within(panel)
    .getAllByRole('listitem')
    .map((li) => li.querySelector('p')!.textContent);
const refresh = (app: ReturnType<typeof open>, ...queryKey: string[]) =>
  act(() => app.queryClient.invalidateQueries({ queryKey }));
const settled = (app: ReturnType<typeof open>) =>
  waitFor(() => expect(app.queryClient.isFetching()).toBe(0));

/** An answer that waits until the test sends one. */
function held() {
  let send!: (res: Response) => void;
  const response = new Promise<Response>((resolve) => (send = resolve));
  return { answer: () => response, send };
}

const EXPIRED = { connections: [connection('Jira', 'expired')] };
const ONLY_JIRA = { catalog: [row('Jira')] };
const NONE = { catalog: [], connections: [], grants: [], skills: [], usage: NO_CALLS };

describe('the heading', () => {
  it('everything works', async () => {
    open();
    await title('Everything works');
    expect(
      screen.getByText('Every service you use is ready, and nothing waits for you.'),
    ).toBeTruthy();
    noNeeds();
  });

  it.each<[string, Partial<Data>, string, string]>([
    ['a sign-in', EXPIRED, '1 thing needs you', 'The other services you use and your agents work.'],
    [
      'a sign-in and a token',
      { ...EXPIRED, tokens: [token('ci', { expiresAt: inDays(9) })] },
      '2 things need you',
      'The other services you use and your agents work.',
    ],
    [
      'a review',
      { reviews: [review(1)] },
      '1 thing needs you',
      'The services you use and your agents work.',
    ],
    [
      'more than is listed',
      { reviews: [1, 2, 3, 4, 5, 6, 7].map((n) => review(n)) },
      '7 things need you',
      'The services you use and your agents work.',
    ],
    [
      'the token of the only agent',
      { grants: [], tokens: [token('ci', { expiresAt: inDays(9) })] },
      '1 thing needs you',
      'The services you use and your agents work.',
    ],
    [
      'a review, with nothing connected',
      { reviews: [review(1)], ...ONLY_JIRA, connections: [connection('Jira', 'missing')] },
      '1 thing needs you',
      'Until you sign in to a service, your agents have none to use.',
    ],
    [
      'the only service',
      { ...EXPIRED, catalog: [row('Jira')] },
      '1 thing needs you',
      'Until you sign in to a service, your agents have none to use.',
    ],
  ])('counts all that waits: %s', async (_, data, text, hint) => {
    serve(data);
    open({ role: 'admin' });
    await title(text);
    expect(screen.getByText(hint)).toBeTruthy();
  });

  it('a service never connected is no debt, but without any other nothing "works"', async () => {
    serve({ connections: [connection('Jira', 'missing')] });
    const app = open();
    await title('Everything works');
    noNeeds();
    serve({ catalog: [row('Jira')] });
    await refresh(app);
    await title('No service connected');
    expect(screen.getByText('Sign in to one, and your agents can use it.')).toBeTruthy();
  });

  it.each<[string, Partial<Data>]>([
    ['none', { grants: [] }],
    [
      'only expired tokens',
      { grants: [], tokens: [token('ci', { expiresAt: '2020-01-01T00:00:00Z' })] },
    ],
  ])('without an agent: %s', async (_, data) => {
    serve({ ...data, ...EXPIRED });
    const { user } = open();
    await title('No agent connected');
    // What waits is there all the same.
    expect(rows(await needs())).toEqual(['Sign in to Jira again']);
    expect(within(await agents()).getByText('No agents connected')).toBeTruthy();
    await user.click(screen.getAllByRole('button', { name: 'Connect an agent' })[0]!);
    expect(await screen.findByRole('dialog', { name: 'Connect an agent' })).toBeTruthy();
  });

  it.each<[ConnectionSummary['status'], Partial<Data>, string]>([
    ['ready', {}, 'Connect one, and it can use the services that are open to you.'],
    [
      'expired',
      {},
      'Connect one, and it can use the services that are ready. The rest needs your sign-in.',
    ],
    [
      'missing',
      {},
      'Connect one, and it can use the services that are ready. The rest needs your sign-in.',
    ],
    ['expired', ONLY_JIRA, 'Connect one, then sign in to the services it should use.'],
    ['missing', ONLY_JIRA, 'Connect one, then sign in to the services it should use.'],
  ])('without an agent and with a sign-in that is %s', async (status, data, text) => {
    serve({ grants: [], connections: [connection('Jira', status)], ...data });
    open();
    await title('No agent connected');
    expect(screen.getByText(text)).toBeTruthy();
  });

  const PARTS = ['catalog', 'connections', 'grants', 'tokens', 'reviews'] as const;
  it.each(PARTS)('claims nothing without %s', async (name) => {
    serve(EXPIRED);
    answers[name] = broken;
    const app = open({ role: 'admin' });
    await screen.findByRole('alert');
    await settled(app);
    expect(heading().parentElement!.textContent).toBe('Home');
  });

  it.each(PARTS)('claims nothing with stale %s, and does again after an answer', async (name) => {
    const app = open({ role: 'admin' });
    await title('Everything works');
    const good = answers[name];
    answers[name] = broken;
    await refresh(app);
    await title('Home');
    expect(heading().parentElement!.textContent).toBe('Home');
    answers[name] = good;
    await app.user.click(screen.getByRole('button', { name: 'Try again' }));
    await title('Everything works');
  });

  it('does not rest on the statistics or the skills', async () => {
    answers.usage = broken;
    answers.skills = broken;
    open();
    await title('Everything works');
    expect(screen.getAllByRole('alert')).toHaveLength(2);
  });

  it('an administrator is asked for nothing that only administrators have', async () => {
    const app = open({ role: 'admin' });
    await title('Everything works');
    await settled(app);
    expect(asked).not.toContain('folders');
    expect(new Set(asked).size).toBe(NAMES.length - 1);
  });
});

describe('without services', () => {
  it('an administrator adds a server', async () => {
    serve(NONE);
    open({ role: 'admin' });
    await title('Add a server');
    const link = screen.getByRole('link', { name: 'Add a server' });
    expect(link.getAttribute('href')).toBe('/admin/servers/new');
    expect(page().textContent).not.toMatch(/first/);
  });

  it('a member is told to wait', async () => {
    serve(NONE);
    open();
    await title('No services yet');
    expect(screen.getByText(/Your administrator has not opened any to you/)).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Add a server' })).toBeNull();
  });

  it('agents and skills stay, the empty statistics do not', async () => {
    serve({ ...NONE, skills: [skillSetEntry()] });
    const app = open();
    await title('No services yet');
    await settled(app);
    expect(within(await skills()).getByText('deploy-docker')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Last 7 days' })).toBeNull();
    noNeeds();
    await app.user.click(within(await agents()).getByRole('button', { name: 'Connect an agent' }));
    expect(await screen.findByRole('dialog', { name: 'Connect an agent' })).toBeTruthy();
  });

  it('what waits and what was called is there', async () => {
    serve({
      ...NONE,
      tokens: [token('ci', { expiresAt: inDays(9) })],
      usage: week([0, 0, 0, 0, 0, 0, 3], [], [used('jira', 3)]),
    });
    open();
    await title('No services yet');
    expect(rows(await needs())).toEqual(['Token “ci” expires in 9 days']);
    const panel = within(await stats());
    expect(panel.getByText('Others')).toBeTruthy();
    expect(panel.queryByText(/jira/i)).toBeNull();
  });

  it('a failure of the statistics is told', async () => {
    serve(NONE);
    answers.usage = broken;
    open();
    await title('No services yet');
    expect(await within(await stats()).findByText('Your calls could not be loaded')).toBeTruthy();
  });

  it.each(['catalog', 'connections'] as const)(
    'an empty list that may be out of date does not say so: %s',
    async (name) => {
      serve(NONE);
      const app = open();
      await title('No services yet');
      answers[name] = broken;
      await refresh(app);
      await title('Home');
    },
  );

  it('the focus on "Add a server" stays on the page when a service comes', async () => {
    serve(NONE);
    const app = open({ role: 'admin' });
    await title('Add a server');
    const link = screen.getByRole('link', { name: 'Add a server' });
    link.focus();
    serve({ catalog: [row('Docs')] });
    await refresh(app);
    await waitFor(() => expect(link.isConnected).toBe(false));
    expect(document.activeElement).toBe(page());
  });
});

describe('what needs the person', () => {
  it('sign-ins, then tokens by their end, then reviews, each with its action', async () => {
    serve({
      ...EXPIRED,
      tokens: [
        token('later', { expiresAt: inDays(9) }),
        token('today', { expiresAt: inDays(0), lastUsedAt: inDays(-1) }),
        token('tomorrow', { expiresAt: inDays(1), lastUsedAt: inDays(-1) }),
        token('far', { expiresAt: inDays(15) }),
      ],
      reviews: [
        review(1, { pending: versionView({ message: 'Safer rules\u200b' }) }),
        review(2, { pending: versionView({ id: 'x', authorName: null }) }),
      ],
      folders: [folderView({ canReview: true })],
    });
    open();
    const panel = await needs();
    await within(panel).findByText('Review skill-1');
    expect(rows(panel)).toEqual([
      'Sign in to Jira again',
      'Token “today” expires in less than a day',
      'Token “tomorrow” expires in 1 day',
      'Token “later” expires in 9 days',
      'Review skill-1',
      'Review skill-2',
    ]);
    const p = within(panel);
    expect(p.getByText('Your sign-in expired. Your agents cannot use it until then.')).toBeTruthy();
    expect(
      p.getAllByText(/^The agent that uses it stops working on [A-Z][a-z]{2} \d+\.$/),
    ).toHaveLength(2);
    // No agent stops for one that nobody has used.
    expect(
      p.getAllByText(/^Nobody has used it yet\. It stops working on [A-Z][a-z]{2} \d+\.$/),
    ).toHaveLength(1);
    // The author's words are shown with what is hidden in them.
    expect(panel.textContent).toMatch(/Anna, Dec 1, .*\. Safer rulesU\+200B/);
    expect(p.getByText(/^unknown user, Dec 1/)).toBeTruthy();
    expect(p.getByRole('button', { name: 'Sign in again to Jira' })).toBeTruthy();
    expect(p.getByRole('button', { name: 'Renew token later' })).toBeTruthy();
    expect(p.getByRole('link', { name: 'Review skill-1' }).getAttribute('href')).toBe(
      '/reviews/skill/skill-1',
    );
  });

  it.each([5, 6])('lists five tokens and five reviews at most: %i of each', async (n) => {
    const numbers = Array.from({ length: n }, (_, i) => i + 1);
    serve({
      tokens: numbers.map((i) => token(`t${i}`, { expiresAt: inDays(i) })),
      reviews: numbers.map((i) => review(i)),
    });
    open({ role: 'admin' });
    await title(`${2 * n} things need you`);
    const panel = await needs();
    expect(rows(panel)).toHaveLength(10);
    const more = ['All tokens', 'All reviews'].map(
      (name) => within(panel).queryByRole('link', { name })?.getAttribute('href') ?? null,
    );
    expect(more).toEqual(n === 5 ? [null, null] : ['/tokens', '/reviews']);
  });

  it('a member who reviews nothing is not asked about', async () => {
    const app = open();
    await title('Everything works');
    await settled(app);
    expect(asked).not.toContain('reviews');
  });

  it('"Sign in again" opens the sign-in', async () => {
    serve(EXPIRED);
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Sign in again to Jira' }));
    expect(await screen.findByRole('dialog', { name: 'Sign in to Jira again' })).toBeTruthy();
  });

  it.each([
    ['before', 0],
    ['after', 0],
    ['after', 1],
  ] as const)(
    'after a sign-in its row goes and the focus stays: refreshed %s the dialog closes, %i more',
    async (when, more) => {
      const rest = more ? [connection('Docs', 'expired')] : [];
      const signedIn = [connection('Jira', 'ready', 'pat_user'), ...rest];
      serve({ connections: [connection('Jira', 'expired', 'pat_user'), ...rest] });
      const refreshed = held();
      server.use(
        http.put('/api/connections/jira/pat', () => {
          if (when === 'after') answers.connections = refreshed.answer;
          else serve({ connections: signedIn });
          return new HttpResponse(null, { status: 204 });
        }),
      );
      const { user } = open();
      await user.click(await screen.findByRole('button', { name: 'Sign in again to Jira' }));
      await user.type(await screen.findByLabelText('Your Jira token'), 't{Enter}');
      expect(await screen.findByText('Token for Jira saved')).toBeTruthy();
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      if (when === 'after') refreshed.send(HttpResponse.json(signedIn));
      await waitFor(() => expect(screen.queryByText('Sign in to Jira again')).toBeNull());
      await title(more ? '1 thing needs you' : 'Everything works');
      const heir = more ? await needs() : page();
      await waitFor(() => expect(document.activeElement).toBe(heir));
    },
  );

  it('a token is renewed: the new one stays in sight, the old is no reminder', async () => {
    const old = token('ci', { expiresAt: inDays(9) });
    serve({ tokens: [old] });
    server.use(
      http.post('/api/tokens/ci/rotate', () => {
        const next = token('ci', { id: 'n', createdAt: '2026-11-01T10:00:00Z' });
        serve({ tokens: [next, { ...old, expiresAt: inDays(1) }] });
        return HttpResponse.json(
          { id: 'n', prefix: 'sk_n', token: 'sk_new', expiresAt: inDays(90) },
          { status: 201 },
        );
      }),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Renew token ci' }));
    await user.click(await screen.findByRole('button', { name: 'Renew' }));
    await screen.findByLabelText('Token');
    await waitFor(() => expect(screen.queryByText(/^Token “ci” expires/)).toBeNull());
    expect(screen.getByLabelText('Token')).toHaveProperty('value', 'sk_new');
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await title('Everything works');
    expect(rows(await agents())).toEqual(['Claude Code', 'ci']);
    await waitFor(() => expect(document.activeElement).toBe(page()));
  });

  it.each([
    ['a proxy gave up', () => new HttpResponse('busy', { status: 503 })],
    ['the connection broke', () => HttpResponse.error()],
  ])('sends the person to My agents when the answer was lost: %s', async (_, answer) => {
    serve({ tokens: [token('ci', { expiresAt: inDays(9) })] });
    server.use(http.post('/api/tokens/ci/rotate', answer), http.post('/api/tokens', answer));
    const { user } = open();
    const look = 'A token may have been created: look in My agents.';
    await user.click(await screen.findByRole('button', { name: 'Renew token ci' }));
    await user.click(await screen.findByRole('button', { name: 'Renew' }));
    expect(await screen.findByText(look)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

    await user.click(within(await agents()).getByRole('button', { name: 'Connect an agent' }));
    await user.click(
      await screen.findByRole('button', { name: 'My agent has no browser, use a token' }),
    );
    await user.type(screen.getByLabelText('Name'), 'new');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(await screen.findByText(look)).toBeTruthy();
    expect(screen.queryByText(/check the list/)).toBeNull();
  });

  it('the one-time token stays when the last service goes', async () => {
    serve({ tokens: [token('ci', { expiresAt: inDays(9) })] });
    server.use(
      http.post('/api/tokens/ci/rotate', () =>
        HttpResponse.json(
          { id: 'n', prefix: 'sk_n', token: 'sk_new', expiresAt: inDays(90) },
          { status: 201 },
        ),
      ),
    );
    const app = open();
    await app.user.click(await screen.findByRole('button', { name: 'Renew token ci' }));
    await app.user.click(await screen.findByRole('button', { name: 'Renew' }));
    await screen.findByLabelText('Token');
    serve({ catalog: [], connections: [] });
    await refresh(app);
    expect(await screen.findByText('No services yet')).toBeTruthy();
    expect(screen.getByLabelText('Token')).toHaveProperty('value', 'sk_new');
  });
});

/** The days as a screen reader tells them. */
const days = (panel: HTMLElement) =>
  within(within(panel).getByRole('list', { name: 'Calls by day' }))
    .getAllByRole('listitem')
    .map((li) => li.querySelector('.sr-only')!.textContent);
const mostUsed = (panel: HTMLElement) =>
  within(within(panel).getByRole('list', { name: 'Most used' })).getAllByRole('listitem');

describe('the last 7 days', () => {
  it('says how many calls there were and how many did not work', async () => {
    serve({ usage: week([1000, 0, 0, 0, 0, 0, 234], [2, 0, 0, 0, 0, 0, 1]) });
    open();
    const panel = await stats();
    expect(
      (await within(panel).findByText('1,234', { selector: 'strong' })).parentElement!.textContent,
    ).toBe('1,234 calls by your agents');
    expect(within(panel).getByText('3').parentElement!.textContent).toBe('3 did not work');
  });

  it('one call', async () => {
    serve({ usage: week([0, 0, 0, 0, 0, 0, 1], [], [used('jira', 1)]) });
    open();
    const panel = await stats();
    expect(await within(panel).findByText('call by your agents')).toBeTruthy();
    expect(within(panel).getByText('did not work').parentElement!.textContent).toBe(
      '0 did not work',
    );
    expect(days(panel).at(-1)).toBe('Today: 1 call');
  });

  it('numbers read aloud are those on the page', async () => {
    serve({
      usage: week([12000], [3000], [used('jira', 11000, { failed: 3000, timeout: 2000 })]),
    });
    open();
    const panel = await stats();
    await within(panel).findByText('2,000 of them because a service did not answer in time.');
    expect(days(panel)).toEqual(['Today: 12,000 calls, 3,000 did not work']);
    expect(within(panel).getByRole('link', { name: 'Jira, 11,000 calls' })).toBeTruthy();
  });

  it('the days are a list with the names the server means', async () => {
    open();
    const panel = await stats();
    await within(panel).findByText('75');
    expect(days(panel)).toEqual([
      'Saturday: 9 calls, 2 did not work',
      'Sunday: 0 calls',
      'Monday: 20 calls, 1 did not work',
      'Tuesday: 30 calls',
      'Wednesday: 1 call, 1 did not work',
      'Thursday: 10 calls',
      'Today: 5 calls',
    ]);
    const labels = ['Sat', 'Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Today'];
    for (const label of labels) expect(within(panel).getByText(label)).toBeTruthy();
    // Sizes are attributes: the policy allows no inline styles.
    expect(document.querySelector('main [style]')).toBeNull();
    // Safari takes the role from a list without markers unless it is written out.
    const lists = [...document.querySelectorAll('main ul')];
    expect(lists).toHaveLength(4);
    expect(lists.every((ul) => ul.getAttribute('role') === 'list')).toBe(true);
    const heights = [...panel.querySelectorAll('ul[aria-label="Calls by day"] svg')].map((svg) =>
      Number(svg.getAttribute('height')),
    );
    expect(heights).toHaveLength(6);
    expect(Math.max(...heights)).toBe(112);
  });

  it.each<[string, Partial<Data>, string]>([
    [
      'an expired sign-in',
      { ...EXPIRED, usage: week([9], [8], [used('jira', 9, { failed: 8, signIn: 6 })]) },
      '6 of them because your sign-in to Jira expired.',
    ],
    [
      'a missing sign-in, for all',
      {
        connections: [connection('Jira', 'missing')],
        usage: week([9], [8], [used('jira', 9, { failed: 8, signIn: 8 })]),
      },
      'All of them because you are not signed in to Jira.',
    ],
    [
      'the time',
      { usage: week([9], [8], [used('jira', 9, { failed: 8, timeout: 4 })]) },
      '4 of them because a service did not answer in time.',
    ],
    [
      'the only failure',
      { usage: week([9], [1], [used('jira', 9, { failed: 1, timeout: 1 })]) },
      'Because a service did not answer in time.',
    ],
  ])('the main reason: %s', async (_, data, text) => {
    serve(data);
    open();
    expect(await within(await stats()).findByText(text)).toBeTruthy();
  });

  it('a sign-in is no reason while it may be out of date', async () => {
    serve({ ...EXPIRED, usage: week([9], [8], [used('jira', 9, { failed: 8, signIn: 8 })]) });
    const app = open();
    await screen.findByText(/^All of them because/);
    answers.connections = broken;
    await refresh(app);
    await screen.findByText('Your sign-ins may be out of date');
    expect(screen.queryByText(/because/)).toBeNull();
  });

  it('no reason when none stands out', async () => {
    open();
    await within(await stats()).findByText('4');
    expect(screen.queryByText(/because/i)).toBeNull();
  });

  it('the five most used lead to Tools; what is not open to the person has no name', async () => {
    const names = ['Jira', 'Docs', 'Git&Ea', 'Old', 'Wiki', 'Figma'];
    serve({
      catalog: names.map((n) => row(n)),
      connections: [],
      usage: week(
        [100],
        [],
        [
          used('secret', 40),
          used('', 9),
          used('jira', 20),
          used('git&ea', 10),
          used('docs', 8),
          used('old', 6),
          used('wiki', 4),
          used('figma', 3),
        ],
      ),
    });
    open();
    const panel = await stats();
    await within(panel).findByRole('link', { name: 'Jira, 20 calls' });
    const items = mostUsed(panel);
    expect(items.map((li) => li.querySelector('a')?.getAttribute('href') ?? null)).toEqual([
      '/catalog?q=jira',
      '/catalog?q=git%26ea',
      '/catalog?q=docs',
      '/catalog?q=old',
      '/catalog?q=wiki',
      null,
    ]);
    expect(items.at(-1)!.textContent).toBe('Others52 calls');
    expect(page().textContent).not.toMatch(/secret/);
  });

  it('a week without calls says so', async () => {
    serve({ usage: NO_CALLS });
    open();
    const panel = within(await stats());
    expect(await panel.findByText('No calls in the last 7 days')).toBeTruthy();
    expect(panel.queryByRole('list')).toBeNull();
    await title('Everything works');
  });

  it('without the catalog the card says that the most used cannot be told', async () => {
    answers.catalog = broken;
    open();
    const panel = await stats();
    expect(await within(panel).findByText('75')).toBeTruthy();
    await waitFor(() => expect(within(panel).queryByText('Loading…')).toBeNull());
    expect(within(panel).getByRole('heading', { name: 'Most used' })).toBeTruthy();
    expect(
      within(panel).getByText('Not available while your services cannot be loaded.'),
    ).toBeTruthy();
    expect(within(panel).queryByText('Others')).toBeNull();
  });
});

describe('services that were never connected', () => {
  it('one: a sentence with its button, and the focus after it stays', async () => {
    serve({ connections: [connection('Jira', 'missing', 'pat_user')] });
    server.use(
      http.put('/api/connections/jira/pat', () => {
        serve({ connections: [connection('Jira', 'ready', 'pat_user')] });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    expect(await screen.findByText('Jira is open to you but not connected.')).toBeTruthy();
    await user.click(button('Connect Jira'));
    await user.type(await screen.findByLabelText('Your Jira token'), 't{Enter}');
    await waitFor(() => expect(screen.queryByText(/not connected/)).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(page()));
  });

  it.each([
    [3, '3 services are open to you but not connected: S1, S2 and S3.'],
    [5, '5 services are open to you but not connected: S1, S2, S3 and 2 more.'],
  ])('several: %i', async (n, text) => {
    const names = Array.from({ length: n }, (_, i) => `S${i + 1}`);
    serve({
      catalog: [row('Docs'), ...names.map((x) => row(x))],
      connections: names.map((x) => connection(x, 'missing')),
    });
    open();
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'See services' }).getAttribute('href')).toBe(
      '/catalog?show=need',
    );
  });

  it('is not claimed of sign-ins that may be out of date', async () => {
    serve({ connections: [connection('Jira', 'missing')] });
    const app = open();
    await screen.findByText(/not connected/);
    answers.connections = broken;
    await refresh(app);
    expect(await screen.findByText('Your sign-ins may be out of date')).toBeTruthy();
    expect(screen.queryByText(/not connected/)).toBeNull();
  });
});

it('names that others gave are shown with what is hidden in them', async () => {
  const HIDDEN = 'x\u202ey';
  const SEEN = 'xU+202Ey';
  const artifact = artifactSummary({ slug: 'x', name: HIDDEN, hasPending: true });
  serve({
    catalog: [
      { ...row('Jira'), name: HIDDEN },
      { ...row('Docs'), name: `${HIDDEN}2` },
    ],
    connections: [
      { ...connection('Jira', 'expired'), name: HIDDEN },
      { ...connection('Docs', 'missing'), name: `${HIDDEN}2` },
    ],
    grants: [grant('g', HIDDEN)],
    tokens: [token(HIDDEN, { expiresAt: inDays(9), lastUsedAt: '2026-10-01T10:00:00Z' })],
    skills: [skillSetEntry({ name: HIDDEN })],
    reviews: [review(1, { artifact, pending: versionView({ authorName: HIDDEN }) })],
    usage: week([9], [8], [used('jira', 9, { failed: 8, signIn: 8 })]),
  });
  open({ role: 'admin' });
  await title('3 things need you');
  const waiting = await needs();
  expect(rows(waiting)).toEqual([
    `Sign in to ${SEEN} again`,
    `Token “${SEEN}” expires in 9 days`,
    `Review ${SEEN}`,
  ]);
  expect(waiting.textContent).toContain(`${SEEN}, Dec 1`);
  // Also in what only a screen reader or a tooltip says.
  expect(within(waiting).getByRole('button', { name: `Sign in again to ${SEEN}` })).toBeTruthy();
  expect(within(waiting).getByRole('button', { name: `Renew token ${SEEN}` })).toBeTruthy();
  expect(within(waiting).getByRole('link', { name: `Review ${SEEN}` })).toBeTruthy();
  const panel = await stats();
  expect(panel.textContent).toContain(`your sign-in to ${SEEN} expired.`);
  expect(mostUsed(panel)[0]!.textContent).toBe(`${SEEN}9`);
  expect(within(panel).getByRole('link', { name: `${SEEN}, 9 calls` })).toBeTruthy();
  expect(within(panel).getByTitle(SEEN)).toBeTruthy();
  expect(page().textContent).toContain(`${SEEN}2 is open to you but not connected.`);
  expect(rows(await agents())).toEqual([SEEN, SEEN]);
  expect(rows(await skills())).toEqual([SEEN]);
});

describe('the agents', () => {
  it('shows how each signs in and when it was used', async () => {
    serve({
      tokens: [
        token('laptop', { lastUsedAt: '2026-10-05T10:00:00Z' }),
        token('new'),
        token('dead', { revokedAt: '2026-10-02T10:00:00Z' }),
      ],
    });
    open();
    const panel = await agents();
    await within(panel).findByText('laptop');
    expect(rows(panel)).toEqual(['Claude Code', 'laptop', 'new']);
    const text = within(panel)
      .getAllByRole('listitem')
      .map((li) => li.textContent);
    expect(text[0]).toMatch(/Browser sign-in, used Oct 2/);
    expect(text[1]).toMatch(/Used Oct 5/);
    expect(text[2]).toContain('Not used yet');
    expect(within(panel).queryByRole('link')).toBeNull();
  });

  it('shows five and leads to the rest; a list that is not whole is not counted', async () => {
    serve({ tokens: Array.from({ length: 6 }, (_, i) => token(`t${i}`)) });
    const app = open();
    const panel = await agents();
    const all = await within(panel).findByRole('link', { name: 'All 7 agents' });
    expect(all.getAttribute('href')).toBe('/tokens');
    expect(rows(panel)).toHaveLength(5);
    answers.grants = broken;
    await refresh(app);
    expect(await within(panel).findByRole('link', { name: 'All agents' })).toBeTruthy();
  });

  it.each(['grants', 'tokens'] as const)(
    'an empty list with stale %s does not say that there are none',
    async (name) => {
      serve({ grants: [] });
      const app = open();
      await screen.findByText('No agents connected');
      answers[name] = broken;
      await refresh(app);
      await title('Home');
      expect(screen.queryByText('No agents connected')).toBeNull();
    },
  );

  it.each([
    ['on', () => HttpResponse.json([]), true],
    ['off', () => errorResponse(404, 'not_found'), false],
    ['not known', broken, true],
  ])('the dialog with browser sign-in %s', async (_, grants, offered) => {
    answers.grants = grants;
    const app = open();
    const panel = within(await agents());
    await settled(app);
    await app.user.click(panel.getByRole('button', { name: 'Connect an agent' }));
    await screen.findByRole('dialog', { name: 'Connect an agent' });
    const other = screen.queryByRole('button', { name: 'My agent has no browser, use a token' });
    expect(other !== null).toBe(offered);
  });

  it('the dialog opened before the answer about browser sign-in follows it', async () => {
    const slow = held();
    answers.grants = slow.answer;
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Connect an agent' }));
    await screen.findByRole('dialog', { name: 'Connect an agent' });
    expect(screen.getByLabelText('Connect command')).toBeTruthy();
    slow.send(errorResponse(404, 'not_found'));
    expect(await screen.findByLabelText('Name')).toBeTruthy();
    expect(screen.queryByLabelText('Connect command')).toBeNull();
  });

  it.each([
    ['the heading', 0],
    ['the list', 1],
  ])('a new token from the button of %s becomes an agent, and the focus stays', async (_, i) => {
    answers.grants = () => errorResponse(404, 'not_found');
    server.use(
      http.post('/api/tokens', () => {
        serve({ tokens: [token('mine')] });
        return HttpResponse.json(
          { id: 'mine', prefix: 'sk_abcd', token: 'sk_x', expiresAt: inDays(90) },
          { status: 201 },
        );
      }),
    );
    const { user } = open();
    await title('No agent connected');
    await user.click(screen.getAllByRole('button', { name: 'Connect an agent' })[i]!);
    await user.type(await screen.findByLabelText('Name'), 'mine{Enter}');
    await user.click(await screen.findByRole('button', { name: 'Done' }));
    await title('Everything works');
    expect(rows(await agents())).toEqual(['mine']);
    const heir = i === 0 ? page() : button('Connect an agent');
    await waitFor(() => expect(document.activeElement).toBe(heir));
  });
});

describe('the skills', () => {
  it('shows the first five and leads to all', async () => {
    serve({
      skills: Array.from({ length: 6 }, (_, i) =>
        skillSetEntry({ slug: `s-${i}`, name: `Skill ${i}`, required: i === 1 }),
      ),
    });
    const app = open();
    const panel = within(await skills());
    const items = await panel.findAllByRole('listitem');
    expect(items.map((r) => within(r).getByRole('link').getAttribute('href'))).toEqual(
      [0, 1, 2, 3, 4].map((i) => `/skills/s-${i}`),
    );
    expect(items.map((r) => within(r).queryByText('Required') !== null)).toEqual(
      [0, 1, 2, 3, 4].map((i) => i === 1),
    );
    const all = panel.getByRole('link', { name: 'All 6 skills' });
    expect(all.getAttribute('href')).toBe('/my-skills');
    answers.skills = broken;
    await refresh(app);
    expect(await panel.findByRole('link', { name: 'My skills' })).toBeTruthy();
  });

  it('says when there are none, but not of a list that may be out of date', async () => {
    serve({ skills: [] });
    const app = open();
    const panel = within(await skills());
    expect(await panel.findByText('No skills yet')).toBeTruthy();
    expect(panel.getByRole('link', { name: 'My skills' }).getAttribute('href')).toBe('/my-skills');
    answers.skills = broken;
    await refresh(app);
    expect(await panel.findByText('Your skills may be out of date')).toBeTruthy();
    expect(panel.queryByText('No skills yet')).toBeNull();
  });
});

describe('when a request fails', () => {
  it.each([
    ['catalog', needs, 'Your services could not be loaded'],
    ['connections', needs, 'Your sign-ins could not be loaded'],
    ['folders', needs, 'Your reviews could not be loaded'],
    ['usage', stats, 'Your calls could not be loaded'],
    ['grants', agents, 'The agents you signed in through the browser could not be loaded'],
    ['tokens', agents, 'Your tokens could not be loaded'],
    ['skills', skills, 'Your skills could not be loaded'],
  ] as const)('%s: its part says so and tries again', async (name, part, text) => {
    const good = answers[name];
    answers[name] = broken;
    const app = open();
    const panel = await part();
    const message = await within(panel).findByText(text);
    await settled(app);
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    // The other parts work.
    if (part !== stats) expect(within(await stats()).getByText('75')).toBeTruthy();
    if (name !== 'grants') expect(screen.getByText('Claude Code')).toBeTruthy();
    if (part !== skills) expect(screen.getByText('Deploy with Docker')).toBeTruthy();
    const again = within(message.closest<HTMLElement>('[role="alert"]')!).getByRole('button', {
      name: 'Try again',
    });
    // An attempt keeps the message and the focus.
    const next = held();
    answers[name] = next.answer;
    await app.user.click(again);
    expect(within(panel).getByText(text)).toBeTruthy();
    expect(document.activeElement).toBe(again);
    answers[name] = good;
    next.send(await good());
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(document.activeElement).toBe(part === needs ? page() : panel);
  });

  it('what is known to wait stays beside a failure', async () => {
    serve(EXPIRED);
    answers.reviews = broken;
    answers.catalog = broken;
    open({ role: 'admin' });
    const panel = await needs();
    expect(await within(panel).findByText('Your reviews could not be loaded')).toBeTruthy();
    expect(rows(panel)).toEqual(['Sign in to Jira again']);
    expect(asked).not.toContain('folders');
  });

  it('of the agents those that are known are there', async () => {
    answers.tokens = broken;
    open();
    const panel = await agents();
    expect(await within(panel).findByText('Your tokens could not be loaded')).toBeTruthy();
    expect(rows(panel)).toEqual(['Claude Code']);
  });

  it.each([
    ['shown', [review(1)], 'Your reviews may be out of date'],
    ['none', [], 'Your reviews could not be loaded'],
  ])('folders and reviews that both failed are asked together: %s', async (_, reviews, text) => {
    serve({ folders: [folderView({ canReview: true })], reviews });
    const app = open();
    await waitFor(() => expect(asked).toContain('reviews'));
    await settled(app);
    const { folders: goodFolders, reviews: goodReviews } = answers;
    answers.folders = broken;
    answers.reviews = broken;
    await refresh(app);
    const panel = within(await needs());
    expect(await panel.findByText(text)).toBeTruthy();
    expect(panel.getAllByRole('alert')).toHaveLength(1);
    answers.folders = goodFolders;
    answers.reviews = goodReviews;
    asked = [];
    await app.user.click(panel.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(asked.toSorted()).toEqual(['folders', 'reviews']);
  });

  const all = {
    connections: [connection('Jira', 'expired')],
    tokens: [token('ci', { expiresAt: inDays(9) })],
    folders: [folderView({ canReview: true })],
    reviews: [review(1)],
  };

  it.each([
    ['catalog', 'Your services may be out of date'],
    ['connections', 'Your sign-ins may be out of date'],
    ['reviews', 'Your reviews may be out of date'],
    ['usage', 'Your calls may be out of date'],
    ['grants', 'The agents you signed in through the browser may be out of date'],
    ['tokens', 'Your tokens may be out of date'],
    ['skills', 'Your skills may be out of date'],
  ] as const)('%s: a failed refresh keeps the old data', async (name, text) => {
    serve(all);
    const app = open();
    await title('3 things need you');
    await settled(app);
    const before = screen.getAllByRole('listitem').length;
    answers[name] = broken;
    await refresh(app);
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.getAllByRole('listitem')).toHaveLength(before);
  });

  it.each([
    ['catalog', 403, 'Most used'],
    ['connections', 404, 'Sign in to Jira again'],
    ['grants', 403, 'Claude Code'],
    ['tokens', 403, 'ci'],
    ['tokens', 404, 'Token “ci” expires in 9 days'],
    ['skills', 403, 'Deploy with Docker'],
    ['folders', 403, 'Review skill-1'],
    ['reviews', 404, 'Review skill-1'],
    ['usage', 403, '75'],
    ['usage', 404, 'Calls by day'],
  ] as const)('%s: a %i takes the old data away', async (name, status, text) => {
    serve(all);
    const app = open();
    await title('3 things need you');
    // A heading may stay, without its list.
    const shown = () =>
      screen.queryByText(text, { ignore: 'h3' }) ?? screen.queryByRole('list', { name: text });
    await waitFor(() => expect(shown()).toBeTruthy());
    answers[name] = () => errorResponse(status, 'x');
    await refresh(app);
    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(shown()).toBeNull();
  });
});

describe('while a failed request is made again', () => {
  it.each([
    ['connections', 'Claude Code', 'Still loading your sign-ins…'],
    ['catalog', 'Claude Code', 'Still loading your services…'],
    ['reviews', 'Token “ci” expires in 9 days', 'Still loading your reviews…'],
    ['tokens', 'Claude Code', 'Still loading your agents…'],
  ] as const)('%s: what is known is shown', async (name, known, text) => {
    serve({ tokens: [token('ci', { expiresAt: inDays(9) })] });
    const good = answers[name];
    answers[name] = broken;
    open({ role: 'admin', retry: 3 });
    expect(await screen.findByText(known)).toBeTruthy();
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    answers[name] = good;
    await waitFor(() => expect(screen.queryByText(text)).toBeNull());
  });

  it('a part does not wait for another', async () => {
    serve(EXPIRED);
    answers.grants = held().answer;
    answers.skills = held().answer;
    answers.catalog = held().answer;
    open();
    expect(await screen.findByText('Sign in to Jira again')).toBeTruthy();
    expect(await screen.findByText('75')).toBeTruthy();
    expect(button('Connect an agent')).toBeTruthy();
    expect(heading().textContent).toBe('Home');
  });
});

it.each<[string, string, Partial<Data>, () => Promise<HTMLElement>]>([
  ['a review', 'Review skill-1', { reviews: [review(2)] }, needs],
  ['the way to all reviews', 'All reviews', { reviews: [review(2)] }, needs],
  ['the way to all tokens', 'All tokens', { tokens: [] }, needs],
  ['a skill', 'deploy-docker Deploy with Docker', { skills: [] }, skills],
  ['a service', 'Jira, 60 calls', { catalog: [row('Docs')], connections: [] }, stats],
  ['the way to all agents', 'All 7 agents', { tokens: [] }, agents],
])('the focus on %s that goes stays in its part', async (_, name, next, part) => {
  serve({
    reviews: [1, 2, 3, 4, 5, 6].map((n) => review(n)),
    tokens: [1, 2, 3, 4, 5, 6].map((n) => token(`t${n}`, { expiresAt: inDays(3) })),
  });
  const app = open({ role: 'admin' });
  const link = await screen.findByRole('link', { name });
  await settled(app);
  link.focus();
  serve(next);
  await refresh(app);
  await waitFor(() => expect(link.isConnected).toBe(false));
  expect(document.activeElement).toBe(await part());
});

/** A gateway with `n` problems. */
const sick = (n: number) => ({
  servers: Array.from({ length: n }, (_, i) =>
    serverView({ slug: `s${i}`, name: `S${i}`, lastSyncError: 'boom' }),
  ),
});

describe('the problems of the gateway', () => {
  const PATHS = {
    servers: '/api/servers',
    failing: '/api/calls/failing',
    tokens: '/api/users/expiring-tokens',
  };
  const KEYS = {
    servers: queryKeys.servers,
    failing: queryKeys.failingServers,
    tokens: queryKeys.expiringTokens,
  };
  type Part = keyof typeof PATHS;
  const PARTS = ['servers', 'failing', 'tokens'] as const;
  const FAILED = 'Problems of the gateway could not be checked';
  const fail = (part: Part) => server.use(http.get(PATHS[part], broken));
  /** What the page asks for from now on, of the gateway's problems. */
  const watch = () => {
    const seen: string[] = [];
    server.events.on('request:start', ({ request }) => {
      const { pathname } = new URL(request.url);
      if (Object.values(PATHS).includes(pathname)) seen.push(pathname);
    });
    onTestFinished(() => server.events.removeAllListeners());
    return seen;
  };

  it.each([
    [3, '3 problems in the gateway', 'They affect other people too.'],
    [1, '1 problem in the gateway', 'It affects other people too.'],
  ])('%i are one thing, with the way to Overview', async (n, text, whom) => {
    open({ role: 'admin', gateway: problemHandlers(sick(n)) });
    await title('1 thing needs you');
    expect(screen.getByText('Nothing else waits for you.')).toBeTruthy();
    const panel = await needs();
    expect(rows(panel)).toEqual([text]);
    expect(within(panel).getByText(`${whom} Only administrators see this line.`)).toBeTruthy();
    const link = within(panel).getByRole('link', { name: 'Open Overview' });
    expect(link.getAttribute('href')).toBe('/admin');
  });

  it('come first, and nothing is said to work beside them', async () => {
    serve({ ...EXPIRED, reviews: [review(1)] });
    open({ role: 'admin', gateway: problemHandlers(sick(2)) });
    await title('3 things need you');
    expect(rows(await needs())).toEqual([
      '2 problems in the gateway',
      'Sign in to Jira again',
      'Review skill-1',
    ]);
    expect(heading().parentElement!.textContent).toBe('3 things need you');
  });

  it('with no service to use, that is what the heading says', async () => {
    serve({ ...EXPIRED, ...ONLY_JIRA });
    open({ role: 'admin', gateway: problemHandlers(sick(1)) });
    await title('2 things need you');
    expect(
      screen.getByText('Until you sign in to a service, your agents have none to use.'),
    ).toBeTruthy();
  });

  it('none: there is no line', async () => {
    open({ role: 'admin' });
    await title('Everything works');
    noNeeds();
  });

  it.each(PARTS)('nothing is claimed until the %s are there', async (part) => {
    const slow = held();
    serve(EXPIRED);
    open({
      role: 'admin',
      gateway: [http.get(PATHS[part], slow.answer), ...problemHandlers(sick(1))],
    });
    expect(rows(await needs())).toEqual(['Sign in to Jira again']);
    expect(await within(await stats()).findByText('75')).toBeTruthy();
    await screen.findByText('Claude Code');
    expect(heading().parentElement!.textContent).toBe('Home');
    slow.send(HttpResponse.json([]));
    await title(part === 'servers' ? '1 thing needs you' : '2 things need you');
  });

  it.each(PARTS)('the %s fail: the page says so, and asks for them alone again', async (part) => {
    const gateway = problemHandlers(sick(2));
    const app = open({ role: 'admin', gateway: [http.get(PATHS[part], broken), ...gateway] });
    const panel = await needs();
    expect(await within(panel).findByText(FAILED)).toBeTruthy();
    await settled(app);
    expect(heading().parentElement!.textContent).toBe('Home');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(within(panel).queryByRole('listitem')).toBeNull();
    expect(within(await stats()).getByText('75')).toBeTruthy();
    server.use(...gateway);
    const seen = watch();
    await app.user.click(within(panel).getByRole('button', { name: 'Try again' }));
    await title('1 thing needs you');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(seen).toEqual([PATHS[part]]);
    expect(document.activeElement).toBe(panel);
  });

  it.each(PARTS)('are not counted by %s that are out of date', async (part) => {
    const app = open({ role: 'admin', gateway: problemHandlers(sick(2)) });
    await title('1 thing needs you');
    fail(part);
    await act(() => app.queryClient.refetchQueries({ queryKey: KEYS[part], exact: true }));
    await title('Home');
    expect(within(await needs()).getByText(FAILED)).toBeTruthy();
    expect(screen.queryByText('2 problems in the gateway')).toBeNull();
  });

  it('the page says that it is still looking after an attempt that failed', async () => {
    let attempts = 0;
    const answer = () => (++attempts === 1 ? broken() : HttpResponse.json([]));
    const gateway = [http.get(PATHS.failing, answer), ...problemHandlers()];
    open({ role: 'admin', retry: 1, gateway });
    expect(await screen.findByText('Still looking for problems in the gateway…')).toBeTruthy();
    await title('Everything works');
    expect(screen.queryByText(/Still looking/)).toBeNull();
  });

  it.each<[string, Partial<Data>, string]>([
    ['with services', {}, 'Everything works'],
    ['without services', NONE, 'No services yet'],
    ['in the guide', { usage: { ...NO_CALLS, hasCalls: false } }, 'Welcome, Anna'],
  ])('a member is not asked about: %s', async (_, data, text) => {
    serve(data);
    const seen = watch();
    const app = open();
    await title(text);
    await settled(app);
    expect(seen).toEqual([]);
  });

  it('the guide of an administrator neither shows nor asks for them, Home after it does', async () => {
    serve({ usage: { ...NO_CALLS, hasCalls: false } });
    const seen = watch();
    const app = open({ role: 'admin', gateway: problemHandlers(sick(3)) });
    await title('Welcome, Anna');
    await settled(app);
    expect(seen).toEqual([]);
    await app.user.click(button('Skip the guide'));
    expect(rows(await needs())).toEqual(['3 problems in the gateway']);
    await title('Your agent has not called anything yet');
  });

  it('Home without services stays as it is while there are none', async () => {
    serve(NONE);
    const seen = watch();
    const app = open({ role: 'admin' });
    await title('Add a server');
    await waitFor(() => expect(seen).toHaveLength(PARTS.length));
    await settled(app);
    noNeeds();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('Home without services has the line too', async () => {
    serve(NONE);
    open({ role: 'admin', gateway: problemHandlers(sick(3)) });
    expect(rows(await needs())).toEqual(['3 problems in the gateway']);
    await title('Add a server');
  });

  it.each(PARTS)('Home without services says it when the %s fail', async (part) => {
    serve(NONE);
    open({
      role: 'admin',
      gateway: [http.get(PATHS[part], broken), ...problemHandlers(sick(3))],
    });
    expect(await within(await needs()).findByText(FAILED)).toBeTruthy();
    await title('Add a server');
  });

  it.each<[string, Name, () => void]>([
    ['services', 'catalog', () => serve({ catalog: [row('Jira', 5)] })],
    ['agents', 'grants', () => serve({ grants: [] })],
  ])(
    'a new administrator is told of them when the %s fail, and gets the guide after that',
    async (_, part, repair) => {
      serve({ usage: { ...NO_CALLS, hasCalls: false } });
      answers[part] = broken;
      const app = open({ role: 'admin', gateway: problemHandlers(sick(2)) });
      expect(await screen.findByText('2 problems in the gateway')).toBeTruthy();
      await title('Home');
      repair();
      await app.user.click(button('Try again'));
      await title('Welcome, Anna');
      expect(screen.queryByText('2 problems in the gateway')).toBeNull();
    },
  );

  it('the focus on the way to Overview stays when the line goes', async () => {
    serve(EXPIRED);
    const app = open({ role: 'admin', gateway: problemHandlers(sick(1)) });
    const link = await screen.findByRole('link', { name: 'Open Overview' });
    await settled(app);
    link.focus();
    server.use(...problemHandlers());
    await refresh(app, 'servers');
    await waitFor(() => expect(link.isConnected).toBe(false));
    expect(document.activeElement).toBe(await needs());
  });

  it('Overview opens with what Home knows', async () => {
    signIn('admin');
    server.use(
      ...problemHandlers(sick(2)),
      http.get('/api/calls/summary', () => new Promise<never>(() => {})),
      http.get('/api/audit', () => HttpResponse.json([])),
    );
    const { user } = renderWithApp(routes, { route: '/' });
    const link = await screen.findByRole('link', { name: 'Open Overview' });
    // From here on nothing about the problems is answered.
    server.use(...PARTS.map((part) => http.get(PATHS[part], () => new Promise<never>(() => {}))));
    await user.click(link);
    await screen.findByRole('group', { name: 'Overview' });
    expect(heading().textContent).toBe('2 problems in the gateway');
    expect(screen.getByText('S0: the tools could not be updated')).toBeTruthy();
  });
});
