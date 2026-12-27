import type {
  CatalogServer,
  ConnectionSummary,
  FolderView,
  OAuthGrantSummary,
  ReviewItem,
  SkillSetEntry,
  TokenSummary,
} from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import {
  artifactSummary,
  folderView,
  reviewItem,
  skillSetEntry,
  versionView,
} from '../../test/fixtures.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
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

const URLS = {
  catalog: '/api/catalog',
  connections: '/api/connections',
  grants: '/api/oauth/grants',
  tokens: '/api/tokens',
  skills: '/api/skill-set',
  folders: '/api/folders',
  reviews: '/api/reviews',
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
  asked = [];
  answers = {
    catalog: broken,
    connections: broken,
    grants: broken,
    tokens: broken,
    skills: broken,
    folders: broken,
    reviews: broken,
  };
  serve({
    catalog: [row('Jira', 5), row('Docs', 1)],
    connections: [connection('Jira', 'ready')],
    grants: [grant('g', 'Claude Code')],
    tokens: [],
    skills: [skillSetEntry()],
    folders: [folderView()],
    reviews: [],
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
}: { role?: 'admin' | 'member'; retry?: number } = {}) => {
  signIn(role);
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

const DIAGRAM = 'Services your administrator opened to you';
const title = (name: string) => screen.findByRole('heading', { level: 1, name });
const button = (name: string) => screen.getByRole('button', { name });
const list = (name: string) => screen.findByRole('list', { name });
const items = async (name: string) => within(await list(name)).getAllByRole('listitem');
const service = async (name: string) =>
  within(await list('Your services'))
    .findByText(name, { selector: '[title]' })
    .then((e) => e.closest('li')!);
const agent = async (name: string) =>
  within(await list('Your agents'))
    .findByText(name, { selector: '[title]' })
    .then((e) => e.closest('li')!);
const region = (name: string) => screen.findByRole('region', { name });
const diagram = () => region(DIAGRAM);
const waiting = () => region('Waiting for you');
const skills = () => region('Skills your agents get');
const refresh = (app: ReturnType<typeof open>, ...queryKey: string[]) =>
  act(() => app.queryClient.invalidateQueries({ queryKey }));
const settled = (app: ReturnType<typeof open>) =>
  waitFor(() => expect(app.queryClient.isFetching()).toBe(0));

const drawings = () => [...document.querySelectorAll('svg[data-slot="lines"]')];
/** The looks of the lines to the services, from the first row down. */
const lines = () =>
  [...drawings()[1]!.querySelectorAll('path')].map(
    (line) =>
      ({ '1 7': 'dotted', '8 7': 'dashed' })[line.getAttribute('stroke-dasharray') ?? ''] ??
      'solid',
  );

/** An answer that waits until the test sends one. */
function held() {
  let send!: (res: Response) => void;
  const response = new Promise<Response>((resolve) => (send = resolve));
  return { answer: () => response, send };
}

describe('the headline', () => {
  it('everything is ready', async () => {
    open();
    await title('Your agents can use everything');
    expect(screen.getByText('Every service open to you is ready.')).toBeTruthy();
  });

  it.each([
    [['Jira'], '1 service needs your sign-in', 'Until then your agents cannot use Jira.'],
    [
      ['Jira', 'Linear'],
      '2 services need your sign-in',
      'Until then your agents cannot use Jira and Linear.',
    ],
    [
      ['Jira', 'Linear', 'Sentry'],
      '3 services need your sign-in',
      'Until then your agents cannot use Jira, Linear and Sentry.',
    ],
    [
      ['Jira', 'Linear', 'Sentry', 'Figma', 'Miro'],
      '5 services need your sign-in',
      'Until then your agents cannot use Jira, Linear, Sentry and 2 more.',
    ],
  ])('names the services that wait: %j', async (names, text, hint) => {
    serve({
      catalog: names.map((n) => row(n)),
      connections: names.map((n, i) => connection(n, i % 2 ? 'expired' : 'missing')),
    });
    open();
    await title(text);
    // Nothing else is open to the person, so nothing is said about a rest.
    expect(screen.getByText(hint)).toBeTruthy();
  });

  it('says that the rest works when there is a rest', async () => {
    serve({ connections: [connection('Jira', 'missing')] });
    open();
    await title('1 service needs your sign-in');
    expect(
      screen.getByText('Until then your agents cannot use Jira. The rest already works.'),
    ).toBeTruthy();
  });

  it.each([
    ['ready', 'It takes about a minute.'],
    ['missing', 'It takes about a minute. Then sign in to the services it should use.'],
  ] as const)('without agents asks for the first one: %s', async (status, hint) => {
    serve({ grants: [], connections: [connection('Jira', status)] });
    open();
    await title('Connect your first agent');
    expect(screen.getByText(hint)).toBeTruthy();
  });

  it('an administrator without services adds the first server', async () => {
    serve({ catalog: [], connections: [] });
    open({ role: 'admin' });
    await title('Add the first server');
    const link = screen.getByRole('link', { name: 'Add a server' });
    expect(link.getAttribute('href')).toBe('/admin/servers/new');
    expect(screen.queryByRole('region', { name: DIAGRAM })).toBeNull();
  });

  it('a member without services is told to wait', async () => {
    serve({ catalog: [], connections: [] });
    open();
    await title('No services yet');
    expect(screen.getByText(/Your administrator has not opened any to you/)).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Add a server' })).toBeNull();
  });

  it.each(['grants', 'tokens'] as const)(
    'an empty list of agents with stale %s does not ask for the first one',
    async (name) => {
      serve({ grants: [] });
      const app = open();
      await title('Connect your first agent');
      answers[name] = broken;
      await refresh(app);
      await title('Home');
      expect(screen.queryByText(/It takes about a minute/)).toBeNull();
    },
  );

  it.each(['catalog', 'connections', 'grants', 'tokens'] as const)(
    'claims nothing without %s',
    async (name) => {
      answers[name] = broken;
      const app = open();
      await screen.findAllByRole('alert');
      await settled(app);
      const heading = screen.getByRole('heading', { level: 1 });
      expect(heading.textContent).toBe('Home');
      expect(heading.parentElement!.textContent).toBe('Home');
    },
  );
});

/** Which of the two panels under the diagram are there. */
const panels = () =>
  ['Skills your agents get', 'Waiting for you'].filter((name) =>
    screen.queryByRole('region', { name }),
  );

describe('without services', () => {
  const none = { catalog: [], connections: [], skills: [], tokens: [], reviews: [] };

  it('the header is alone while nothing else is there', async () => {
    const slow = held();
    serve(none);
    answers.skills = slow.answer;
    const app = open({ role: 'admin' });
    await title('Add the first server');
    expect(panels()).toEqual([]);
    slow.send(HttpResponse.json([]));
    await settled(app);
    expect(panels()).toEqual([]);
  });

  it.each(['grants', 'tokens'] as const)('the header does not wait for the %s', async (name) => {
    const slow = held();
    serve(none);
    answers[name] = slow.answer;
    const app = open({ role: 'admin' });
    await title('Add the first server');
    expect(screen.queryByRole('region', { name: DIAGRAM })).toBeNull();
    slow.send(HttpResponse.json([]));
    await settled(app);
    await title('Add the first server');
  });

  it('while the services load there is the diagram, whatever the agents are', async () => {
    const slow = held();
    serve({ ...none, grants: [] });
    answers.catalog = slow.answer;
    const app = open({ role: 'admin' });
    await diagram();
    await waitFor(() => expect(app.queryClient.isFetching()).toBe(1));
    await title('Home');
    slow.send(HttpResponse.json([]));
    await title('Add the first server');
    expect(screen.queryByRole('region', { name: DIAGRAM })).toBeNull();
  });

  it('the focus on "Add a server" stays on the page when a service comes', async () => {
    serve(none);
    const app = open({ role: 'admin' });
    await title('Add the first server');
    const link = screen.getByRole('link', { name: 'Add a server' });
    link.focus();
    serve({ catalog: [row('Docs')] });
    await refresh(app);
    await waitFor(() => expect(link.isConnected).toBe(false));
    expect(screen.getByRole('main').contains(document.activeElement)).toBe(true);
  });

  it.each([
    ['skills', { skills: [skillSetEntry()] }, 'Skills your agents get'],
    ['a token', { tokens: [token('ci', { expiresAt: inDays(9) })] }, 'Waiting for you'],
    ['a review', { reviews: [review(1)] }, 'Waiting for you'],
  ])('%s: only its part is there', async (_, data, name) => {
    serve({ ...none, ...data });
    const app = open({ role: 'admin' });
    await title('Add the first server');
    await region(name);
    await settled(app);
    expect(panels()).toEqual([name]);
  });

  it.each([
    ['skills', 'Skills your agents get'],
    ['tokens', 'Waiting for you'],
    ['reviews', 'Waiting for you'],
  ] as const)('%s: a failure is told, and its part goes with it', async (name, part) => {
    serve(none);
    const good = answers[name];
    answers[name] = broken;
    const app = open({ role: 'admin' });
    const panel = within(await region(part));
    await title('Add the first server');
    await settled(app);
    expect(panels()).toEqual([part]);
    answers[name] = good;
    await app.user.click(panel.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(panels()).toEqual([]));
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Home' }));
  });
});

describe('the services', () => {
  const mix = {
    catalog: [row('Jira', 5), row('Docs', 1), row('Old'), row('Gitea'), row('Bare', 0)],
    connections: [
      connection('Jira', 'ready', 'pat_user'),
      connection('Old', 'expired'),
      connection('Gitea', 'missing'),
    ],
  };

  it('shows each with its state in words and what to do', async () => {
    serve(mix);
    open();
    expect((await service('Jira')).textContent).toContain('Connected');
    expect((await service('Docs')).textContent).toContain('Works right away');
    expect((await service('Old')).textContent).toContain('Sign-in expired');
    expect((await service('Gitea')).textContent).toContain('Not connected');
    expect(within(await service('Bare')).getByText('No tools')).toBeTruthy();
    const names = (await items('Your services')).map(
      (li) => li.querySelector('[title]')!.textContent,
    );
    expect(names).toEqual(['Old', 'Gitea', 'Jira', 'Docs', 'Bare']);
    expect(lines()).toEqual(['dashed', 'dotted', 'solid', 'solid', 'solid']);
    // A working service needs no button, also when its token could be replaced.
    expect(within(await service('Jira')).queryByRole('button')).toBeNull();
    const tools = within(await service('Jira')).getByRole('link', { name: '5 tools, Jira' });
    expect(tools.getAttribute('href')).toBe('/catalog');
  });

  it.each([
    ['Connect Gitea', 'Sign in to Gitea'],
    ['Sign in again to Old', 'Sign in to Old again'],
  ])('"%s" opens "%s"', async (action, dialog) => {
    serve(mix);
    const { user } = open();
    await service('Gitea');
    await user.click(button(action));
    expect(await screen.findByRole('dialog', { name: dialog })).toBeTruthy();
  });

  it.each(['before', 'after'])(
    'a saved token connects the service, and the focus stays: refreshed %s the dialog closes',
    async (when) => {
      serve({ connections: [connection('Jira', 'missing', 'pat_user')] });
      const refreshed = held();
      server.use(
        http.put('/api/connections/jira/pat', () => {
          if (when === 'after') answers.connections = refreshed.answer;
          else serve({ connections: [connection('Jira', 'ready', 'pat_user')] });
          return new HttpResponse(null, { status: 204 });
        }),
      );
      const { user } = open();
      await service('Jira');
      await user.click(button('Connect Jira'));
      await user.type(await screen.findByLabelText('Your Jira token'), 't{Enter}');
      expect(await screen.findByText('Token for Jira saved')).toBeTruthy();
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      if (when === 'after') {
        refreshed.send(HttpResponse.json([connection('Jira', 'ready', 'pat_user')]));
      }
      expect(await within(await service('Jira')).findByText('Connected')).toBeTruthy();
      await title('Your agents can use everything');
      await waitFor(() =>
        expect(screen.getByRole('main').contains(document.activeElement)).toBe(true),
      );
    },
  );

  it.each([6, 7])('shows six at most: %i', async (n) => {
    const names = Array.from({ length: n }, (_, i) => `S${i}`);
    serve({ catalog: names.map((x) => row(x)), connections: [connection(`S${n - 1}`, 'missing')] });
    open();
    expect(await service(`S${n - 1}`)).toBeTruthy();
    expect(await items('Your services')).toHaveLength(6);
    const more = '6 of 7 services. Those that need your sign-in come first.';
    if (n === 6) {
      expect(screen.queryByRole('link', { name: 'All services' })).toBeNull();
    } else {
      expect(screen.getByText(more)).toBeTruthy();
      const link = screen.getByRole('link', { name: 'All services' });
      expect(link.getAttribute('href')).toBe('/catalog');
    }
  });

  it.each([1, 7])('a service just connected stays among the six: %i more wait', async (n) => {
    const others = Array.from({ length: 8 }, (_, i) => `S${i}`);
    const waitingOnes = others.slice(0, n).map((x) => connection(x, 'missing'));
    serve({
      catalog: [...others, 'Zed'].map((x) => row(x)),
      connections: [connection('Zed', 'missing', 'pat_user'), ...waitingOnes],
    });
    // With seven others that wait it is not among the first six: here it comes first.
    if (n === 7) serve({ catalog: ['Zed', ...others].map((x) => row(x)) });
    server.use(
      http.put('/api/connections/zed/pat', () => {
        serve({ connections: [connection('Zed', 'ready', 'pat_user'), ...waitingOnes] });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await service('Zed');
    await user.click(button('Connect Zed'));
    await user.type(await screen.findByLabelText('Your Zed token'), 't{Enter}');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Connect Zed' })).toBeNull());
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect((await service('Zed')).textContent).toContain('Connected');
    expect(await items('Your services')).toHaveLength(6);
  });

  it('the whole of a long name is there', async () => {
    const name = 'Customer support knowledge base and ticket search for a team';
    serve({ catalog: [row(name)], connections: [] });
    open();
    const li = await service(name);
    expect(li.querySelector('[title]')!.getAttribute('title')).toBe(name);
  });
});

describe('the agents', () => {
  it('shows how each signs in and when it was used', async () => {
    serve({
      tokens: [
        token('laptop', { lastUsedAt: '2026-10-05T10:00:00Z' }),
        token('ci', { expiresAt: inDays(9) }),
        token('new'),
        token('dead', { revokedAt: '2026-10-02T10:00:00Z' }),
      ],
    });
    open();
    expect((await agent('Claude Code')).textContent).toContain('Browser sign-in');
    expect((await agent('laptop')).textContent).toMatch(/Used Oct 5/);
    expect((await agent('ci')).textContent).toContain('Token expires in 9 days');
    expect((await agent('new')).textContent).toContain('Not used yet');
    const all = await items('Your agents');
    expect(all).toHaveLength(5);
    expect(within(all.at(-1)!).getByRole('button', { name: 'Connect an agent' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'All agents' })).toBeNull();
  });

  it('shows five and leads to the rest', async () => {
    serve({ tokens: Array.from({ length: 6 }, (_, i) => token(`t${i}`)) });
    open();
    await agent('t0');
    expect(await items('Your agents')).toHaveLength(6);
    expect(screen.getByText('5 of 7 agents.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All agents' }).getAttribute('href')).toBe('/tokens');
  });

  it.each([
    ['on', () => HttpResponse.json([]), true],
    ['off', () => errorResponse(404, 'not_found'), false],
    ['not known', broken, true],
  ])('the dialog with browser sign-in %s', async (_, grants, offered) => {
    answers.grants = grants;
    const app = open();
    await service('Jira');
    await settled(app);
    await app.user.click(button('Connect an agent'));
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

  it('a new token becomes an agent, and the focus returns', async () => {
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
    await title('Connect your first agent');
    await user.click(button('Connect an agent'));
    await user.type(await screen.findByLabelText('Name'), 'mine{Enter}');
    await user.click(await screen.findByRole('button', { name: 'Done' }));
    expect(await agent('mine')).toBeTruthy();
    await title('Your agents can use everything');
    await waitFor(() => expect(document.activeElement).toBe(button('Connect an agent')));
  });
});

describe('the skills', () => {
  it('shows the first five and leads to all', async () => {
    serve({
      skills: Array.from({ length: 6 }, (_, i) =>
        skillSetEntry({ slug: `s-${i}`, name: `Skill ${i}`, required: i === 1 }),
      ),
    });
    open();
    const panel = within(await skills());
    const rows = await panel.findAllByRole('listitem');
    expect(rows).toHaveLength(5);
    expect(rows.map((r) => within(r).getByRole('link').getAttribute('href'))).toEqual(
      [0, 1, 2, 3, 4].map((i) => `/skills/s-${i}`),
    );
    expect(rows.map((r) => within(r).queryByText('Required') !== null)).toEqual(
      [0, 1, 2, 3, 4].map((i) => i === 1),
    );
    const all = panel.getByRole('link', { name: 'All 6 skills' });
    expect(all.getAttribute('href')).toBe('/my-skills');
  });

  it('says when there are none', async () => {
    serve({ skills: [] });
    open();
    const panel = within(await skills());
    expect(await panel.findByText('No skills yet')).toBeTruthy();
    expect(panel.getByRole('link', { name: 'My skills' }).getAttribute('href')).toBe('/my-skills');
  });
});

describe('what waits for the person', () => {
  it('nothing, once the tokens and the reviews are known', async () => {
    const slow = held();
    answers.reviews = slow.answer;
    open({ role: 'admin' });
    const panel = within(await waiting());
    await service('Jira');
    await waitFor(() => expect(asked).toContain('reviews'));
    await act(async () => {});
    expect(panel.queryByText('Nothing is waiting')).toBeNull();
    slow.send(HttpResponse.json([]));
    expect(await panel.findByText('Nothing is waiting')).toBeTruthy();
    expect(panel.getByText('Reviews and expiring tokens show up here.')).toBeTruthy();
    expect(asked).not.toContain('folders');
  });

  it('the tokens that expire soon, the soonest first', async () => {
    serve({
      tokens: [
        token('later', { expiresAt: inDays(9) }),
        token('today', { expiresAt: inDays(0) }),
        token('tomorrow', { expiresAt: inDays(1) }),
        token('far', { expiresAt: inDays(15) }),
        token('gone', { expiresAt: '2020-01-01T00:00:00Z' }),
      ],
    });
    open();
    const panel = within(await waiting());
    await panel.findByText('Token “later” expires in 9 days');
    expect(panel.getAllByRole('listitem').map((li) => li.querySelector('p')!.textContent)).toEqual([
      'Token “today” expires in less than a day',
      'Token “tomorrow” expires in 1 day',
      'Token “later” expires in 9 days',
    ]);
    expect(panel.getAllByText(/^The agent stops working on [A-Z][a-z]{2} \d+\.$/)).toHaveLength(3);
  });

  it('a token is renewed, and the focus stays on the page', async () => {
    serve({ tokens: [token('ci', { expiresAt: inDays(9) })] });
    server.use(
      http.post('/api/tokens/ci/rotate', () => {
        serve({ tokens: [token('ci', { id: 'n' })] });
        return HttpResponse.json(
          { id: 'n', prefix: 'sk_n', token: 'sk_new', expiresAt: inDays(90) },
          { status: 201 },
        );
      }),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Renew token ci' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rotate token "ci"?' });
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }));
    // The list refresh takes the row away; the new token stays until the person is done with it.
    await waitFor(() => expect(screen.queryByText(/^Token “ci” expires/)).toBeNull());
    expect(screen.getByLabelText('Token')).toHaveProperty('value', 'sk_new');
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() =>
      expect(screen.getByRole('main').contains(document.activeElement)).toBe(true),
    );
    expect(screen.getByText('Nothing is waiting')).toBeTruthy();
  });

  it('a token replaced by a newer one is neither an agent nor a reminder', async () => {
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
    await user.click(await screen.findByRole('button', { name: 'Rotate' }));
    await screen.findByLabelText('Token');
    await waitFor(() => expect(screen.queryByText(/^Token “ci” expires/)).toBeNull());
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(await screen.findByText('Nothing is waiting')).toBeTruthy();
    expect((await agent('ci')).textContent).toContain('Not used yet');
    await waitFor(() =>
      expect(screen.getByRole('main').contains(document.activeElement)).toBe(true),
    );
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
    await app.user.click(await screen.findByRole('button', { name: 'Rotate' }));
    await screen.findByLabelText('Token');
    serve({ catalog: [], connections: [] });
    await refresh(app);
    expect(await screen.findByText('No services yet')).toBeTruthy();
    expect(screen.getByLabelText('Token')).toHaveProperty('value', 'sk_new');
    await app.user.click(screen.getByRole('button', { name: 'Done' }));
    await waitFor(() =>
      expect(screen.getByRole('main').contains(document.activeElement)).toBe(true),
    );
  });

  it('five reviews and the way to the others', async () => {
    serve({
      folders: [folderView({ canReview: true })],
      reviews: [1, 2, 3, 4, 5, 6].map((n) => review(n)),
    });
    open();
    const panel = within(await waiting());
    const first = await panel.findByRole('link', { name: /^Review skill-1/ });
    expect(first.getAttribute('href')).toBe('/reviews/skill/skill-1');
    expect(first.textContent).toContain('Anna, Dec 1');
    expect(panel.getAllByRole('link', { name: /^Review skill/ })).toHaveLength(5);
    const all = panel.getByRole('link', { name: 'All reviews' });
    expect(all.getAttribute('href')).toBe('/reviews');
  });

  it('five reviews are all of them', async () => {
    serve({ reviews: [1, 2, 3, 4, 5].map((n) => review(n)) });
    open({ role: 'admin' });
    expect(await screen.findByRole('link', { name: /^Review skill-5/ })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'All reviews' })).toBeNull();
  });

  it('a member who reviews nothing is not asked about', async () => {
    const app = open();
    expect(await screen.findByText('Nothing is waiting')).toBeTruthy();
    await settled(app);
    expect(asked).not.toContain('reviews');
  });
});

describe('when a request fails', () => {
  it.each([
    ['catalog', diagram, 'The tools could not be loaded'],
    ['connections', diagram, 'Your sign-ins could not be loaded'],
    ['grants', diagram, 'The agents you signed in through the browser could not be loaded'],
    ['tokens', diagram, 'Your tokens could not be loaded'],
    ['tokens', waiting, 'Your tokens could not be loaded'],
    ['skills', skills, 'Your skills could not be loaded'],
    ['folders', waiting, 'Your reviews could not be loaded'],
  ] as const)('%s: its part says so and tries again', async (name, part, text) => {
    const good = answers[name];
    answers[name] = broken;
    const app = open();
    const panel = within(await part());
    const message = await panel.findByText(text);
    await settled(app);
    // The other parts work.
    if (part !== diagram) expect(await service('Jira')).toBeTruthy();
    if (part !== skills) expect(screen.getByText('Deploy with Docker')).toBeTruthy();
    if (part !== waiting && name !== 'tokens') {
      expect(screen.getByText('Nothing is waiting')).toBeTruthy();
    }
    const again = within(message.closest<HTMLElement>('[role="alert"]')!).getByRole('button', {
      name: 'Try again',
    });
    // An attempt keeps the message and the focus.
    const next = held();
    answers[name] = next.answer;
    await app.user.click(again);
    expect(panel.getByText(text)).toBeTruthy();
    expect(document.activeElement).toBe(again);
    answers[name] = good;
    next.send(await good());
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(document.activeElement).toBe(await part());
  });

  it('the reviews of an administrator', async () => {
    answers.reviews = broken;
    serve({ tokens: [token('ci', { expiresAt: inDays(9) })] });
    open({ role: 'admin' });
    const panel = within(await waiting());
    expect(await panel.findByText('Your reviews could not be loaded')).toBeTruthy();
    // What is known stays.
    expect(panel.getByText('Token “ci” expires in 9 days')).toBeTruthy();
    expect(panel.queryByText('Nothing is waiting')).toBeNull();
  });

  it('does not say that nothing waits while it is not known who reviews', async () => {
    answers.folders = broken;
    const app = open();
    await screen.findByText('Your reviews could not be loaded');
    await settled(app);
    expect(screen.queryByText('Nothing is waiting')).toBeNull();
    expect(asked).not.toContain('reviews');
  });

  it('without the sign-ins the services have no state, no button and no line', async () => {
    answers.connections = broken;
    open();
    const jira = await service('Jira');
    expect(jira.textContent).toBe('JIJira5 tools');
    expect(lines()).toEqual([]);
  });

  it('without the catalog the sign-ins are there with their buttons', async () => {
    answers.catalog = broken;
    serve({ connections: [connection('Jira', 'missing')] });
    open();
    expect(
      within(await service('Jira')).getByRole('button', { name: 'Connect Jira' }),
    ).toBeTruthy();
    expect((await service('Jira')).textContent).not.toMatch(/tool/);
  });

  it('of the agents those that are known are there', async () => {
    answers.tokens = broken;
    open();
    expect(await agent('Claude Code')).toBeTruthy();
    expect(button('Connect an agent')).toBeTruthy();
  });

  it('numbers of a list that is not whole are not told', async () => {
    answers.grants = broken;
    answers.connections = broken;
    serve({
      tokens: Array.from({ length: 6 }, (_, i) => token(`t${i}`)),
      catalog: Array.from({ length: 7 }, (_, i) => row(`S${i}`)),
    });
    open();
    expect(await screen.findByRole('link', { name: 'All agents' })).toBeTruthy();
    expect(await screen.findByRole('link', { name: 'All services' })).toBeTruthy();
    expect(screen.queryByText(/\d of \d/)).toBeNull();
  });

  it('with no service known the part is there without a claim', async () => {
    answers.catalog = broken;
    answers.connections = broken;
    open();
    expect(await screen.findByText('No services to show')).toBeTruthy();
    expect(screen.queryByText('No services yet')).toBeNull();
  });

  it('an empty list that may be out of date does not say that there are no services', async () => {
    serve({ catalog: [], connections: [] });
    const app = open();
    await title('No services yet');
    answers.catalog = broken;
    await refresh(app);
    expect(await screen.findByText('This list may be out of date')).toBeTruthy();
    expect(screen.queryByText('No services yet')).toBeNull();
  });

  it('an empty skill set that may be out of date does not say that there are none', async () => {
    serve({ skills: [] });
    const app = open();
    await screen.findByText('No skills yet');
    answers.skills = broken;
    await refresh(app);
    expect(await screen.findByText('Your skills may be out of date')).toBeTruthy();
    expect(screen.queryByText('No skills yet')).toBeNull();
  });

  it.each(['tokens', 'folders', 'reviews'] as const)(
    'nothing is said to wait with stale %s',
    async (name) => {
      serve({ folders: [folderView({ canReview: true })] });
      const app = open();
      await screen.findByText('Nothing is waiting');
      answers[name] = broken;
      await refresh(app);
      expect(await within(await waiting()).findByRole('alert')).toBeTruthy();
      expect(screen.queryByText('Nothing is waiting')).toBeNull();
    },
  );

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
    const panel = within(await waiting());
    expect(await panel.findByText(text)).toBeTruthy();
    expect(panel.getAllByRole('alert')).toHaveLength(1);
    answers.folders = goodFolders;
    answers.reviews = goodReviews;
    asked = [];
    await app.user.click(panel.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(panel.queryByRole('alert')).toBeNull());
    expect(asked.toSorted()).toEqual(['folders', 'reviews']);
  });

  it.each([
    ['catalog', 500, 'This list may be out of date'],
    ['connections', 500, 'Your sign-ins may be out of date'],
    ['grants', 500, 'The agents you signed in through the browser may be out of date'],
    ['skills', 500, 'Your skills may be out of date'],
    ['reviews', 500, 'Your reviews may be out of date'],
  ] as const)('%s: a failed refresh keeps the old data', async (name, status, text) => {
    serve({ reviews: [review(1)] });
    const app = open({ role: 'admin' });
    await screen.findByRole('link', { name: /^Review skill-1/ });
    await settled(app);
    const before = screen.getAllByRole('listitem').length;
    answers[name] = () => errorResponse(status, 'x');
    await refresh(app);
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.getAllByRole('listitem')).toHaveLength(before);
  });

  it.each([
    ['catalog', 403, () => screen.queryByText('5 tools')],
    ['connections', 404, () => screen.queryByText('Connected')],
    ['grants', 403, () => screen.queryByText('Claude Code')],
    ['tokens', 403, () => screen.queryByText('ci')],
    ['tokens', 404, () => screen.queryByText(/^Token “ci”/)],
    ['skills', 403, () => screen.queryByText('Deploy with Docker')],
    ['folders', 403, () => screen.queryByText('Review skill-1')],
    ['reviews', 404, () => screen.queryByText('Review skill-1')],
  ] as const)('%s: a %i takes the old data away', async (name, status, shown) => {
    serve({
      tokens: [token('ci', { expiresAt: inDays(9) })],
      folders: [folderView({ canReview: true })],
      reviews: [review(1)],
    });
    const app = open();
    await screen.findByText('Review skill-1');
    await waitFor(() => expect(shown()).toBeTruthy());
    answers[name] = () => errorResponse(status, 'x');
    await refresh(app);
    expect((await screen.findAllByRole('alert')).length).toBeGreaterThan(0);
    expect(shown()).toBeNull();
  });
});

describe('while a failed request is made again', () => {
  it.each([
    ['connections', () => service('Jira'), 'Still loading your sign-ins…'],
    ['catalog', () => service('Jira'), 'Still loading the tools…'],
    ['tokens', () => agent('Claude Code'), 'Still loading your agents…'],
    ['reviews', () => screen.findByText(/^Token “ci”/), 'Still loading your reviews…'],
  ] as const)('%s: what is known is shown', async (name, known, text) => {
    serve({ tokens: [token('ci', { expiresAt: inDays(9) })] });
    const good = answers[name];
    answers[name] = broken;
    open({ role: 'admin', retry: 3 });
    expect(await known()).toBeTruthy();
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    answers[name] = good;
    await waitFor(() => expect(screen.queryByText(text)).toBeNull());
  });

  it('a part does not wait for another', async () => {
    answers.grants = held().answer;
    answers.skills = held().answer;
    open();
    expect(await service('Jira')).toBeTruthy();
    expect(await screen.findByText('Nothing is waiting')).toBeTruthy();
    expect(button('Connect an agent')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Home');
  });
});

it('the focus stays on the page when its parts go with the last service', async () => {
  const app = open();
  await service('Jira');
  button('Connect an agent').focus();
  serve({ catalog: [], connections: [] });
  await refresh(app);
  await title('No services yet');
  expect(screen.getByRole('main').contains(document.activeElement)).toBe(true);
});

it.each<[string, string | RegExp, Partial<Data>, () => Promise<HTMLElement>]>([
  ['a review', /^Review skill-1/, { reviews: [] }, waiting],
  ['the way to all reviews', 'All reviews', { reviews: [] }, waiting],
  ['a skill', /^deploy-docker/, { skills: [] }, skills],
  [
    'the tools of a service',
    '5 tools, Jira',
    { connections: [connection('Jira', 'expired')] },
    diagram,
  ],
  ['the way to all services', 'All services', { catalog: [row('Jira')] }, diagram],
  ['the way to all agents', 'All agents', { tokens: [] }, diagram],
])('the focus on %s that goes stays in its part', async (_, name, next, part) => {
  serve({
    catalog: [row('Jira', 5), ...[1, 2, 3, 4, 5, 6].map((n) => row(`S${n}`))],
    reviews: [1, 2, 3, 4, 5, 6].map((n) => review(n)),
    tokens: [1, 2, 3, 4, 5, 6].map((n) => token(`t${n}`)),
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

it('the lines are hidden from everyone who does not see them', async () => {
  open();
  await service('Jira');
  expect(drawings()).toHaveLength(2);
  expect(drawings().every((svg) => svg.getAttribute('aria-hidden') === 'true')).toBe(true);
  expect(document.querySelector('main [style]')).toBeNull();
});
