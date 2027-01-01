import {
  CreateTokenRequest,
  type CatalogServer,
  type ConnectionSummary,
  type MeResponse,
  type OAuthGrantSummary,
  type TokenSummary,
  type UsageResponse,
} from '@mcp/contracts';
import { focusManager } from '@tanstack/react-query';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import { cached } from '../../test/cached.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { wholeText } from '../../test/wholeText.ts';
import { HomePage } from './HomePage.tsx';

const TOKEN = 'sk_abcdSECRETSECRET';
const ADDRESS = 'https://tools.example.com/mcp';
const COMMAND = `claude mcp add --transport http mcp-registry ${ADDRESS}`;
const USE_TOKEN = 'My agent has no browser, use a token';

const row = (name: string, tools = 2): CatalogServer => ({
  slug: name.toLowerCase(),
  name,
  description: `About ${name}`,
  tools: Array.from({ length: tools }, (_, i) => ({
    ref: `${name.toLowerCase()}.tool_${i}`,
    title: null,
    description: '',
    annotations: {},
  })),
});
const connection = (
  name: string,
  status: ConnectionSummary['status'],
  authKind: ConnectionSummary['authKind'] = 'pat_user',
): ConnectionSummary => ({ server: name.toLowerCase(), name, authKind, status });
const grant = (clientName: string): OAuthGrantSummary => ({
  id: clientName,
  clientName,
  clientUri: null,
  startedAt: '2026-12-01T10:00:00Z',
  lastUsedAt: '2026-12-01T10:00:00Z',
});
const token = (name: string, lastUsedAt: string | null = null): TokenSummary => ({
  id: name,
  name,
  prefix: 'sk_abcd',
  createdAt: '2026-12-01T10:00:00Z',
  lastUsedAt,
  revokedAt: null,
  expiresAt: '2099-01-01T00:00:00Z',
});
const SEEN = '2026-12-02T10:00:00Z';

const usage = (servers: Partial<UsageResponse['servers'][number]>[] = []): UsageResponse => {
  const all = servers.map((s) => ({
    server: 'jira',
    calls: 1,
    failed: 0,
    signIn: 0,
    timeout: 0,
    ...s,
  }));
  const sum = (key: 'calls' | 'failed') => all.reduce((n, s) => n + s[key], 0);
  return {
    hasCalls: servers.length > 0,
    days: Array.from({ length: 7 }, (_, i) => ({
      day: `2026-12-0${i + 1}`,
      calls: i === 6 ? sum('calls') : 0,
      failed: i === 6 ? sum('failed') : 0,
    })),
    servers: all,
  };
};

const URLS = {
  catalog: '/api/catalog',
  connections: '/api/connections',
  grants: '/api/oauth/grants',
  tokens: '/api/tokens',
  usage: '/api/usage',
};
type Name = keyof typeof URLS;
interface Data {
  catalog: CatalogServer[];
  connections: ConnectionSummary[];
  grants: OAuthGrantSummary[];
  tokens: TokenSummary[];
  usage: UsageResponse;
}
let answers: Record<Name, () => Response | Promise<Response>>;
let asked: Name[];
const NAMES = ['catalog', 'connections', 'grants', 'tokens', 'usage'] as const;
const serve = (data: Partial<Data>) => {
  for (const name of NAMES) {
    const value = data[name];
    if (value) answers[name] = () => HttpResponse.json(value);
  }
};
const broken = () => errorResponse(500, 'internal');
const count = (name: Name) => asked.filter((n) => n === name).length;

beforeEach(() => {
  localStorage.clear();
  asked = [];
  answers = { catalog: broken, connections: broken, grants: broken, tokens: broken, usage: broken };
  serve({
    catalog: [row('Jira'), row('Grafana')],
    connections: [connection('Jira', 'missing')],
    grants: [],
    tokens: [],
    usage: usage(),
  });
  server.use(
    http.get('/api/skill-set', () => HttpResponse.json([])),
    http.post('/api/tokens', async ({ request }) => {
      const { name } = CreateTokenRequest.parse(await request.json());
      serve({ tokens: [token(name)] });
      return HttpResponse.json(
        { id: name, prefix: 'sk_abcd', expiresAt: '2099-01-01T00:00:00Z', token: TOKEN },
        { status: 201 },
      );
    }),
    ...NAMES.map((name) =>
      http.get(URLS[name], () => {
        asked.push(name);
        return answers[name]();
      }),
    ),
  );
});
afterEach(() => {
  focusManager.setFocused(undefined);
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const open = (userId = 'u1', role: 'admin' | 'member' = 'member') => {
  signIn(role, userId, ADDRESS);
  if (role === 'admin') server.use(http.get('/api/reviews', () => HttpResponse.json([])));
  const app = renderWithApp([
    {
      element: (
        <AuthProvider>
          <RequireAuth />
        </AuthProvider>
      ),
      children: [
        { path: '/', element: <HomePage /> },
        { path: '*', element: <h1>Elsewhere</h1> },
      ],
    },
  ]);
  return app;
};
type App = ReturnType<typeof open>;

const title = (name: string) => screen.findByRole('heading', { level: 1, name });
const heading = () => screen.getByRole('heading', { level: 1 }).textContent;
const STEPS = ['Connect your agent', 'Sign in to your services', 'Ask your agent something'];
const step = (n: number) => screen.getByRole('button', { name: new RegExp(`^${STEPS[n - 1]}`) });
/** Without its number. */
const textOf = (n: number) => step(n).textContent.replace(/^\d/, '');
const expanded = () =>
  STEPS.flatMap((_, i) => (step(i + 1).getAttribute('aria-expanded') === 'true' ? [i + 1] : []));
const button = (name: string | RegExp) => screen.getByRole('button', { name });
const refresh = (app: App, ...names: Name[]) =>
  act(async () => {
    const keys = { grants: ['oauth', 'grants'], usage: ['usage'] } as Partial<
      Record<Name, string[]>
    >;
    await Promise.all(
      names.map((n) => app.queryClient.invalidateQueries({ queryKey: keys[n] ?? [n] })),
    );
  });
const said = () => screen.getByTestId('guide-said').textContent;
const agentComes = async (app: App) => {
  serve({ grants: [grant('Claude Code')] });
  await refresh(app, 'grants');
};
async function createToken(app: App, name = 'laptop') {
  const use = screen.queryByRole('button', { name: USE_TOKEN });
  if (use) await app.user.click(use);
  await app.user.type(screen.getByLabelText('Name'), name);
  await app.user.click(button('Create'));
  await screen.findByText('The token is shown only once');
}
/** How many texts there are to copy. */
const blocks = () => screen.getAllByRole('button', { name: /^(Copy|Copied): / }).length;
const hasToken = () => document.body.innerHTML.includes('SECRET');
const disabled = (name: string | RegExp) => button(name).ariaDisabled === 'true';
/** Sends the form of step 1; the answer comes with the function returned. */
async function beginToken(app: App) {
  let send!: (r: Response) => void;
  server.use(http.post('/api/tokens', () => new Promise<Response>((r) => (send = r))));
  await app.user.click(button(USE_TOKEN));
  await app.user.type(screen.getByLabelText('Name'), 'laptop');
  await app.user.click(button('Create'));
  await waitFor(() => expect(disabled('Skip the guide')).toBe(true));
  return (response?: Response) =>
    act(async () => {
      send(
        response ??
          HttpResponse.json(
            { id: 't', prefix: 'sk', expiresAt: '2099-01-01T00:00:00Z', token: TOKEN },
            { status: 201 },
          ),
      );
      await Promise.resolve();
    });
}
/** What a button is described by. */
const why = (name: string) => {
  const id = button(name).getAttribute('aria-describedby');
  return id === null ? null : document.getElementById(id)?.textContent;
};
const callComes = async (app: App) => {
  serve({ usage: usage([{}]) });
  await refresh(app, 'usage');
};

describe('who sees it', () => {
  it('a person whose agents have never made a call, also an administrator', async () => {
    open('u1', 'admin');
    await title('Welcome, Anna');
    expect(
      screen.getByText('Three steps, and your agent can work with your team’s services.'),
    ).toBeTruthy();
    expect(expanded()).toEqual([1]);
    expect(screen.queryByRole('region', { name: 'Your agents' })).toBeNull();
  });

  it('not one with calls, without services, or of whom that is not known', async () => {
    serve({ usage: usage([{}]) });
    const first = open();
    await title('No agent connected');
    first.unmount();
    serve({ usage: usage(), catalog: [], connections: [] });
    const second = open();
    await title('No services yet');
    second.unmount();
    serve({ catalog: [row('Jira')] });
    answers.usage = broken;
    open();
    await screen.findByText('Your calls could not be loaded');
    expect(heading()).toBe('No agent connected');
  });

  it('not one whose calls the server has deleted since, in a browser that knew of them', async () => {
    serve({ usage: usage([{}]), connections: [connection('Jira', 'ready')] });
    serve({ grants: [grant('Claude Code')] });
    const first = open();
    await title('Everything works');
    first.unmount();
    serve({ usage: usage() });
    const second = open();
    await title('Everything works');
    // Said of the week, which is true, and nothing about a guide the person never left.
    expect(await screen.findByText('No calls in the last 7 days')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Go on with the guide' })).toBeNull();
    second.unmount();
    serve({ grants: [] });
    const third = open();
    await title('No agent connected');
    third.unmount();
    // Another person of the same browser is new.
    open('u2');
    await title('Welcome, Anna');
  });

  it('an earlier answer is no reason to show it: calls may have come since', async () => {
    const app = open();
    await title('Welcome, Anna');
    await act(() => app.router.navigate('/else'));
    await title('Elsewhere');
    let send!: (r: Response) => void;
    answers.usage = () => new Promise<Response>((r) => (send = r));
    serve({ grants: [grant('Claude Code')], connections: [connection('Jira', 'ready')] });
    await act(() => app.router.navigate('/'));
    await title('Home');
    await waitFor(() => expect(count('usage')).toBe(2));
    expect(heading()).toBe('Home');
    act(() => send(HttpResponse.json(usage([{}]))));
    await title('Everything works');
  });

  it('starts at the first step that is not done', async () => {
    serve({ grants: [grant('Claude Code')] });
    const first = open();
    await title('Welcome, Anna');
    expect(expanded()).toEqual([2]);
    expect(textOf(1)).toBe('Connect your agentClaude Code is connectedDone');
    first.unmount();
    serve({ connections: [connection('Jira', 'ready')] });
    open();
    await title('Welcome, Anna');
    expect(expanded()).toEqual([3]);
    expect(textOf(2)).toBe('Sign in to your servicesJira connectedDone');
  });
});

describe('the steps', () => {
  it('open one at a time and close, by the keyboard too', async () => {
    const { user } = open();
    await title('Welcome, Anna');
    await user.click(step(3));
    expect(expanded()).toEqual([3]);
    await user.keyboard('{Enter}');
    expect(expanded()).toEqual([]);
    expect(document.activeElement).toBe(step(3));
    await user.tab({ shift: true });
    await user.keyboard(' ');
    expect(expanded()).toEqual([2]);
    const body = document.getElementById(step(2).getAttribute('aria-controls')!)!;
    expect(within(body).getByText('Jira')).toBeTruthy();
  });

  it('stay with what is typed when a request fails or a list is asked again', async () => {
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(button(USE_TOKEN));
    await app.user.type(screen.getByLabelText('Name'), 'lap');
    for (const name of NAMES) answers[name] = broken;
    await refresh(app, ...NAMES);
    expect(heading()).toBe('Welcome, Anna');
    expect(screen.getByLabelText('Name')).toHaveProperty('value', 'lap');
    expect(document.activeElement).toBe(screen.getByLabelText('Name'));
    expect(screen.getByText('The last check did not work. This page keeps trying.')).toBeTruthy();
  });
});

describe('step 1', () => {
  it('gives the command with the address of the gateway, and says that it waits', async () => {
    const { user } = open();
    await title('Welcome, Anna');
    expect(screen.getByText(wholeText(COMMAND))).toBeTruthy();
    expect(screen.getByText('This page notices your agent by itself.')).toBeTruthy();
    await user.click(button('Copy: Connect command'));
    expect(await navigator.clipboard.readText()).toBe(COMMAND);
    expect(button('Copied: Connect command').textContent).toBe('Copied');
    expect(screen.getByText('Waiting for your agent. This page goes on by itself.')).toBeTruthy();
    await user.click(screen.getByRole('radio', { name: 'Codex' }));
    expect(screen.getByText(wholeText(`codex mcp add mcp-registry --url ${ADDRESS}`))).toBeTruthy();
    expect(button('Copy: Connect command')).toBeTruthy();
  });

  it('without a clipboard the text is selected', async () => {
    const { user } = open();
    await title('Welcome, Anna');
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('no'));
    await user.click(button('Copy: Connect command'));
    expect(await screen.findByText(/^Could not copy: the text is selected/)).toBeTruthy();
    expect(window.getSelection()!.toString()).toBe(COMMAND);
  });

  it('without sign-in through the browser there is only the token', async () => {
    answers.grants = () => errorResponse(404, 'not_found');
    open();
    await title('Welcome, Anna');
    expect(screen.getByLabelText('Name')).toBeTruthy();
    expect(
      screen.queryByRole('button', { name: 'Sign in through the browser instead' }),
    ).toBeNull();
    expect(screen.queryByText(COMMAND)).toBeNull();
  });

  it('a token that was created but not used is waited for', async () => {
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    expect(
      screen.getByText(wholeText(`${COMMAND} --header "Authorization: Bearer ${TOKEN}"`)),
    ).toBeTruthy();
    expect(await screen.findByText('Waiting for “laptop”')).toBeTruthy();
    expect(textOf(1)).toBe('Connect your agent');
    expect(expanded()).toEqual([1]);
    await app.user.click(step(3));
    expect(textOf(1)).toBe('Connect your agentWaiting for “laptop”');
    // Kept while the person looks elsewhere.
    await app.user.click(step(1));
    expect(screen.getByText('The token is shown only once')).toBeTruthy();
  });

  it('the token is nowhere but on the page, and gone when it is dismissed', async () => {
    const log = (['log', 'info', 'warn', 'error', 'debug'] as const).map((m) =>
      vi.spyOn(console, m),
    );
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    const stored = () =>
      [cached(app.queryClient), ...Object.entries(localStorage), ...Object.entries(sessionStorage)]
        .join()
        .includes('SECRET');
    expect(stored()).toBe(false);
    expect(JSON.stringify(app.router.state.location)).not.toContain('SECRET');
    await app.user.click(button('Done'));
    expect(document.body.innerHTML.includes('SECRET')).toBe(false);
    expect(stored()).toBe(false);
    expect(log.some((m) => JSON.stringify(m.mock.calls).includes('SECRET'))).toBe(false);
    expect(screen.getByText('Waiting for “laptop”')).toBeTruthy();
    await app.user.click(button('Connect in another way'));
    expect(screen.getByText(wholeText(COMMAND))).toBeTruthy();
  });

  it('the token is not shown to the next person in the same tab', async () => {
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    act(() => {
      app.queryClient.setQueryData<MeResponse>(
        ['auth', 'me'],
        (me) => me && { ...me, userId: 'u2', name: 'Boris' },
      );
    });
    await title('Welcome, Boris');
    expect(document.body.innerHTML.includes('SECRET')).toBe(false);
  });
});

describe('an agent appears', () => {
  it('step 2 opens by itself and is announced', async () => {
    const app = open();
    await title('Welcome, Anna');
    await agentComes(app);
    await waitFor(() => expect(expanded()).toEqual([2]));
    expect(textOf(1)).toBe('Connect your agentClaude Code is connectedDone');
    const status = screen.getByTestId('guide-said');
    expect(status.getAttribute('role')).toBe('status');
    expect(said()).toBe('Claude Code is connected. Next step: Sign in to your services.');
    expect(document.activeElement).toBe(document.body);
  });

  it('with nothing to sign in to, the question comes next', async () => {
    serve({ connections: [] });
    const app = open();
    await title('Welcome, Anna');
    expect(textOf(2)).toMatch(/Done$/);
    await agentComes(app);
    await waitFor(() => expect(expanded()).toEqual([3]));
  });

  it('a button in use keeps the focus: step 2 opens under it', async () => {
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(button('Copy: Connect command'));
    const copy = button('Copied: Connect command');
    await agentComes(app);
    await waitFor(() => expect(expanded()).toEqual([1, 2]));
    expect(document.activeElement).toBe(copy);
    await app.user.click(button('Next'));
    expect(expanded()).toEqual([2]);
    expect(document.activeElement).toBe(step(2));
  });

  it('a button that was only clicked with the mouse is not in use', async () => {
    const app = open();
    await title('Welcome, Anna');
    const copy = button('Copy: Connect command');
    await app.user.click(copy);
    // jsdom calls every focus visible.
    vi.spyOn(copy, 'matches').mockReturnValue(false);
    await agentComes(app);
    await waitFor(() => expect(expanded()).toEqual([2]));
    // Not lost, although the button is gone.
    expect(document.activeElement).toBe(step(2));
  });

  it('a field in use keeps the focus and its text', async () => {
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(button(USE_TOKEN));
    const field = screen.getByLabelText('Name');
    await app.user.type(field, 'lap');
    await agentComes(app);
    await waitFor(() => expect(expanded()).toEqual([1, 2]));
    expect(document.activeElement).toBe(field);
    expect(field).toHaveProperty('value', 'lap');
  });

  it('what is typed stays, also after the person left the field', async () => {
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(button(USE_TOKEN));
    const field = screen.getByLabelText('Name');
    await app.user.type(field, 'lap');
    await app.user.click(document.body);
    expect(document.activeElement).toBe(document.body);
    await agentComes(app);
    await waitFor(() => expect(expanded()).toEqual([1, 2]));
    expect(screen.getByLabelText('Name')).toHaveProperty('value', 'lap');
  });

  it('a field that was emptied again is not in use', async () => {
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(button(USE_TOKEN));
    const field = screen.getByLabelText('Name');
    await app.user.type(field, 'lap');
    await app.user.clear(field);
    await app.user.click(document.body);
    await agentComes(app);
    await waitFor(() => expect(expanded()).toEqual([2]));
  });

  it('a token that is not copied yet stays on the screen, and the person goes on', async () => {
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    serve({ tokens: [token('laptop', SEEN)] });
    await refresh(app, 'tokens');
    await waitFor(() => expect(said()).toBe('“laptop” is connected. Choose Next to go on.'));
    expect(expanded()).toEqual([1]);
    expect(screen.getByText('The token is shown only once')).toBeTruthy();
    await app.user.click(button('Next'));
    expect(expanded()).toEqual([2]);
    expect(document.body.innerHTML.includes('SECRET')).toBe(false);
  });

  it('a person who is at another step stays there', async () => {
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(step(3));
    await agentComes(app);
    await waitFor(() => expect(said()).toBe('Claude Code is connected.'));
    expect(expanded()).toEqual([3]);
  });

  it('step 1 leads on and offers one more agent', async () => {
    serve({ grants: [grant('Claude Code')], tokens: [token('laptop', SEEN)] });
    const { user } = open();
    await title('Welcome, Anna');
    await user.click(step(1));
    expect(screen.getByText('Claude Code and “laptop” are connected.')).toBeTruthy();
    await user.click(button('Connect another agent'));
    expect(await screen.findByRole('dialog', { name: 'Connect an agent' })).toBeTruthy();
  });
});

const list = () => screen.getByRole('list', { name: 'Sign in to your services' });

const rows = () =>
  within(list())
    .getAllByRole('listitem')
    .map((li) => li.querySelector('p')!.textContent);

describe('step 2', () => {
  it('expired first, six at most, and says what is left', async () => {
    const all = ['A', 'B', 'C', 'D', 'E', 'F', 'G', 'H'];
    serve({
      grants: [grant('Claude Code')],
      catalog: [...all.map((n) => row(n)), row('Free')],
      connections: all.map((n) => connection(n, n === 'H' ? 'expired' : 'missing')),
    });
    open();
    await title('Welcome, Anna');
    expect(rows()).toEqual(['H', 'A', 'B', 'C', 'D', 'E']);
    expect(screen.getByText('2 more services ask for your sign-in.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'See services' }).getAttribute('href')).toBe(
      '/catalog?show=need',
    );
    expect(screen.getByText('Free already works without a sign-in.')).toBeTruthy();
    expect(button('Sign in again to H').textContent).toBe('Sign in again');
  });

  it('a service that was signed in to stays in its place as connected', async () => {
    serve({
      grants: [grant('Claude Code')],
      catalog: [row('Jira'), row('Docs')],
      connections: [connection('Jira', 'missing'), connection('Docs', 'missing')],
    });
    server.use(
      http.put('/api/connections/jira/pat', () => {
        serve({ connections: [connection('Jira', 'ready'), connection('Docs', 'missing')] });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await title('Welcome, Anna');
    expect(button('Skip for now')).toBeTruthy();
    await user.click(button('Connect Jira'));
    const dialog = within(await screen.findByRole('dialog'));
    await user.type(dialog.getByLabelText(/Jira/), 'pat');
    await user.click(dialog.getByRole('button', { name: 'Connect' }));
    expect(await within(list()).findByText('Connected')).toBeTruthy();
    expect(rows()).toEqual(['Jira', 'Docs']);
    expect(expanded()).toEqual([2]);
    await user.click(button('Next'));
    expect(expanded()).toEqual([3]);
    expect(document.activeElement).toBe(step(3));
    expect(textOf(2)).toBe('Sign in to your servicesJira connectedDone');
  });

  it('can be skipped, and that is not called done', async () => {
    serve({ grants: [grant('Claude Code')] });
    const { user } = open();
    await title('Welcome, Anna');
    await user.click(button('Skip for now'));
    expect(expanded()).toEqual([3]);
    expect(textOf(2)).toBe(
      'Sign in to your services1 service already works without a sign-inSkipped',
    );
  });

  it('is done at once when no service asks for a sign-in', async () => {
    serve({ connections: [] });
    const { user } = open();
    await title('Welcome, Anna');
    expect(textOf(2)).toMatch(/Done$/);
    await user.click(step(2));
    expect(screen.getByText('None of your services asks you to sign in now.')).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Sign in to your services' })).toBeNull();
  });

  it('tells that the sign-ins may be out of date', async () => {
    serve({ grants: [grant('Claude Code')] });
    const app = open();
    await title('Welcome, Anna');
    answers.connections = broken;
    await refresh(app, 'connections');
    expect(await screen.findByText('Your sign-ins may be out of date')).toBeTruthy();
    expect(rows()).toEqual(['Jira']);
  });
});

describe('step 3', () => {
  it('has questions for the services that are ready, and copies them', async () => {
    serve({ grants: [grant('Claude Code')], connections: [connection('Jira', 'ready')] });
    const { user } = open();
    await title('Welcome, Anna');
    expect(screen.getByText('Paste one of these to your agent:')).toBeTruthy();
    expect(screen.getByText('This page shows when the first call arrives.')).toBeTruthy();
    await user.click(button('Copy: What is assigned to me in Jira?'));
    expect(await navigator.clipboard.readText()).toBe('What is assigned to me in Jira?');
    expect(screen.getByText('Waiting for the first call of your agent.')).toBeTruthy();
    // Only one of them is in the clipboard.
    await user.click(button('Copy: Which alerts are firing now?'));
    expect(button('Copy: What is assigned to me in Jira?')).toBeTruthy();
    expect(button('Copied: Which alerts are firing now?')).toBeTruthy();
  });

  it('without an agent says that step 1 comes first', async () => {
    const { user } = open();
    await title('Welcome, Anna');
    await user.click(step(3));
    expect(screen.getByText('Step 1 comes first: connect your agent there.')).toBeTruthy();
    expect(screen.queryByText('This page shows when the first call arrives.')).toBeNull();
  });

  it('without a service that is ready points to step 2', async () => {
    serve({ grants: [grant('Claude Code')], catalog: [row('Jira')] });
    const { user } = open();
    await title('Welcome, Anna');
    await user.click(step(3));
    expect(
      screen.getByText(
        'None of your services is ready for a question. Sign in to one in step 2 first.',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/Paste/)).toBeNull();
  });

  it('services without tools: step 2 would not help', async () => {
    serve({ grants: [grant('Claude Code')], catalog: [row('Free', 0)], connections: [] });
    open();
    await title('Welcome, Anna');
    expect(
      screen.getByText('None of your services has a tool your agent could call now.'),
    ).toBeTruthy();
  });
});

/** What the last screen offers. */
const next = () =>
  within(screen.getByRole('region', { name: 'What you can do next' }))
    .getAllByRole('listitem')
    .map((li) => li.querySelector('p')!.textContent);

describe('the first call', () => {
  const READY = { grants: [grant('Claude Code')], connections: [connection('Jira', 'ready')] };
  const call = async (app: App, ...servers: Parameters<typeof usage>[0] & object) => {
    serve({ usage: usage(servers) });
    await refresh(app, 'usage');
  };

  it('leads to the last screen, and from there to Home', async () => {
    serve({ ...READY, connections: [...READY.connections, connection('Docs', 'missing')] });
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(step(3));
    await app.user.click(button('Copy: What is assigned to me in Jira?'));
    expect(screen.queryByText('Connect more services')).toBeNull();
    await call(app, {});
    await title('Your agent works');
    const text = 'Claude Code has made its first call through the gateway, to Jira.';
    expect(screen.getByText(text)).toBeTruthy();
    // Not told twice when the name of the agent comes.
    expect(said()).toBe(
      'Your agent works. Your agent has made its first call through the gateway, to Jira.',
    );
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Home' }));
    expect(screen.getByText('Docs is waiting for your sign-in.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open tools' }).getAttribute('href')).toBe(
      '/catalog?show=need',
    );
    expect(screen.getByRole('link', { name: 'Open the library' }).getAttribute('href')).toBe(
      '/skills',
    );
    await app.user.click(button('Connect an agent'));
    await screen.findByRole('dialog', { name: 'Connect an agent' });
    await app.user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

    // A later failure does not take it away.
    answers.usage = broken;
    await refresh(app, 'usage');
    expect(heading()).toBe('Your agent works');
    serve({ usage: usage([{}]) });
    await refresh(app, 'usage');
    await app.user.click(button('Go to Home'));
    await title('Everything works');
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Home' }));
  });

  it.each<[string, Partial<Data>, Parameters<typeof usage>[0], string, string]>([
    [
      'of one of several agents, to several services',
      { grants: [grant('Claude Code'), grant('Codex')] },
      [{}, { server: 'grafana' }],
      'Your agent works',
      'Your agent has made its first call through the gateway.',
    ],
    [
      'to a service the person does not see',
      {},
      [{ server: 'secret' }],
      'Your agent works',
      'Claude Code has made its first call through the gateway.',
    ],
    [
      'that did not work',
      {},
      [{ failed: 1, timeout: 1 }],
      'Your agent is connected',
      'Claude Code has made its first call through the gateway, to Jira. The call did not work: the service did not answer in time.',
    ],
    [
      'without the sign-in it needs',
      { connections: [connection('Jira', 'expired'), connection('Docs', 'ready')] },
      [{ failed: 1, signIn: 1 }],
      'Your agent is connected',
      'Claude Code has made its first call through the gateway, to Jira. The call did not work: your sign-in to Jira expired.',
    ],
    [
      'and others, none of which worked',
      {},
      [{ calls: 2, failed: 2 }],
      'Your agent is connected',
      'Claude Code has made its first call through the gateway, to Jira. None of its calls has worked so far.',
    ],
    [
      'that has not ended',
      {},
      [{ calls: 0 }],
      'Your agent is connected',
      'Claude Code has made its first call through the gateway.',
    ],
  ])('says only what is known: a call %s', async (_, data, servers, name, text) => {
    serve({ ...READY, ...data });
    const app = open();
    await title('Welcome, Anna');
    await call(app, ...servers!);
    await title(name);
    expect(screen.getByText(text)).toBeTruthy();
  });

  it('one that worked is a success, with the services that wait as something to do', async () => {
    serve({ ...READY, connections: [connection('Jira', 'ready'), connection('Docs', 'missing')] });
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(step(3));
    await call(app, { calls: 2, failed: 1 });
    await title('Your agent works');
    expect(document.querySelector('.text-success')).toBeTruthy();
    expect(document.querySelector('.text-warning')).toBeNull();
    expect(next()[0]).toBe('Connect more services');
  });

  it.each<[ConnectionSummary['status'], string, string]>([
    ['missing', 'Sign in to Jira', 'Connect Jira'],
    ['expired', 'Sign in to Jira again', 'Sign in again to Jira'],
  ])('one without the sign-in it needs leads to it first: %s', async (status, name, action) => {
    serve({ ...READY, connections: [connection('Jira', status), connection('Docs', 'missing')] });
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(step(3));
    await call(app, { failed: 1, signIn: 1 });
    await title('Your agent is connected');
    expect(document.querySelector('.text-success')).toBeNull();
    expect(document.querySelector('.text-warning')).toBeTruthy();
    expect(next().slice(0, 2)).toEqual([name, 'Connect more services']);
    expect(screen.getByText('Docs is waiting for your sign-in.')).toBeTruthy();

    server.use(
      http.put('/api/connections/jira/pat', () => {
        serve({ connections: [connection('Jira', 'ready'), connection('Docs', 'missing')] });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    await app.user.click(button(action));
    await app.user.type(await screen.findByLabelText('Your Jira token'), 't{Enter}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(next()[0]).toBe('Connect more services'));
    expect(document.activeElement).not.toBe(document.body);
  });

  it('one that failed for another reason, or has not ended, is no success', async () => {
    serve(READY);
    const app = open();
    await title('Welcome, Anna');
    await call(app, { calls: 0 });
    await title('Your agent is connected');
    expect(document.querySelector('.text-success')).toBeNull();
    expect(document.querySelector('.text-warning')).toBeNull();
    await call(app, { failed: 1 });
    await waitFor(() => expect(document.querySelector('.text-warning')).toBeTruthy());
    expect(next()[0]).toBe('Give your agents skills');
  });

  it('names an agent only after the lists were asked again', async () => {
    serve(READY);
    const app = open();
    await title('Welcome, Anna');
    answers.tokens = () => errorResponse(400, 'invalid');
    await call(app, {});
    await title('Your agent works');
    await waitFor(() => expect(app.queryClient.isFetching()).toBe(0));
    const text = ' has made its first call through the gateway, to Jira.';
    expect(screen.getByText(`Your agent${text}`)).toBeTruthy();
    expect(screen.queryByText(`Claude Code${text}`)).toBeNull();
  });
});

describe('a new token goes only by an act of the person in step 1, or by Finish', () => {
  const NOTE = /^Your new token is in step 1, and it is shown only once/;
  const WARNING = /When you choose Finish, it is gone for good/;
  const CALLED = 'Your agent has made its first call.';
  const HELD = `${CALLED} Choose Next to go on.`;

  it.each([
    ['Claude Code', /^Copy: Connect command/],
    ['Codex', /^Copy: .*(variable|token|export|Token)/],
  ])('copying for %s does not dismiss it: another agent and a call come', async (kind, copy) => {
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    await app.user.click(screen.getByRole('radio', { name: kind }));
    const [first] = screen.getAllByRole('button', { name: copy });
    await app.user.click(first!);
    const before = blocks();
    await agentComes(app);
    await waitFor(() => expect(said()).toBe('Claude Code is connected. Choose Next to go on.'));
    expect(expanded()).toEqual([1]);
    expect(blocks()).toBe(before);
    await callComes(app);
    await waitFor(() => expect(said()).toBe(HELD));
    expect(blocks()).toBe(before);
    expect(hasToken()).toBe(true);
    await app.user.click(button('Next'));
    await title('Your agent works');
    expect(hasToken()).toBe(false);
  });

  it('while it is created nothing leads on, and it is shown when it comes', async () => {
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    await agentComes(app);
    await waitFor(() => expect(said()).toBe('Claude Code is connected.'));
    expect(disabled('Next')).toBe(true);
    await app.user.click(button('Next'));
    expect(expanded()).toEqual([1]);
    await answer();
    await screen.findByText('The token is shown only once');
    expect(disabled('Next')).toBe(false);
  });

  it('the page does not say that it goes on by itself, which it does not then', async () => {
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(button('Copy: Connect command'));
    expect(screen.getByText('Waiting for your agent. This page goes on by itself.')).toBeTruthy();
    const answer = await beginToken(app);
    expect(screen.getByText('Waiting for your agent.')).toBeTruthy();
    answers.tokens = broken;
    await answer();
    await screen.findByText('The token is shown only once');
    expect(document.body.textContent).not.toContain('goes on by itself');
  });

  it('it is there for a person who left step 1 and comes back, with an agent or without', async () => {
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    await app.user.click(step(2));
    expect(screen.getByText('Your token is being created in step 1.')).toBeTruthy();
    await agentComes(app);
    await answer();
    await screen.findByText(NOTE);
    expect(expanded()).toEqual([2]);
    await app.user.click(step(1));
    expect(screen.getByText('The token is shown only once')).toBeTruthy();
    expect(hasToken()).toBe(true);
  });

  it('it stays for a person whose earlier agent was removed, when another one comes', async () => {
    serve({ grants: [grant('Codex')] });
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(step(1));
    serve({ grants: [] });
    await refresh(app, 'grants');
    await screen.findByRole('button', { name: USE_TOKEN });
    await createToken(app);
    await agentComes(app);
    await waitFor(() => expect(said()).toBe('Claude Code is connected. Choose Next to go on.'));
    expect(hasToken()).toBe(true);
  });

  it('a creation that failed holds nothing', async () => {
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    await agentComes(app);
    await callComes(app);
    await waitFor(() => expect(said()).toBe(CALLED));
    await answer(errorResponse(400, 'invalid'));
    await waitFor(() => expect(disabled('Next')).toBe(false));
    expect(said()).toBe(HELD);
    expect(disabled('Skip the guide')).toBe(false);
    await app.user.click(button('Next'));
    await title('Your agent works');
  });

  it('a creation that failed while the person is at another step is told there', async () => {
    const FAILED = 'Your token could not be created. Open step 1 to try again.';
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    await app.user.click(step(2));
    await answer(errorResponse(400, 'invalid'));
    await waitFor(() => expect(said()).toBe(FAILED));
    expect(screen.getByText(FAILED, { ignore: '.sr-only' })).toBeTruthy();
    expect(disabled('Skip the guide')).toBe(false);
    // There the form says why, with the name still in it.
    await app.user.click(step(1));
    expect(screen.queryByText(FAILED)).toBeNull();
    expect(screen.getByRole('alert')).toBeTruthy();
    expect(screen.getByLabelText('Name')).toHaveProperty('value', 'laptop');
  });

  it.each([
    ['by Next', false],
    ['when the guide goes on by itself', true],
  ])(
    'a creation that failed is over when the person goes on without it, %s',
    async (_, byItself) => {
      const app = open();
      await title('Welcome, Anna');
      const answer = await beginToken(app);
      await answer(errorResponse(400, 'invalid'));
      await screen.findByRole('alert');
      const told: string[] = [];
      const watcher = new MutationObserver(() => told.push(said()));
      watcher.observe(screen.getByTestId('guide-said'), {
        childList: true,
        characterData: true,
        subtree: true,
      });
      if (byItself) {
        await app.user.clear(screen.getByLabelText('Name'));
        await app.user.click(document.body);
      }
      await agentComes(app);
      if (!byItself) {
        await waitFor(() => expect(expanded()).toEqual([1, 2]));
        await app.user.click(button('Next'));
      }
      await waitFor(() => expect(expanded()).toEqual([2]));
      // Step 1 has no form any more.
      expect(document.body.textContent).not.toContain('Your token could not be created');
      await app.user.click(step(3));
      expect(document.body.textContent).not.toContain('Your token could not be created');
      watcher.disconnect();
      expect(told.join(' ')).not.toContain('Your token could not be created');
    },
  );

  it('a refusal of the days is told, and leaves the focus where the person went', async () => {
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    const codex = screen.getByRole('radio', { name: 'Codex' });
    await app.user.click(codex);
    await answer(errorResponse(422, 'invalid_request', 'days: must be from 1 to 90'));
    await waitFor(() =>
      expect(screen.getAllByRole('status').map((s) => s.textContent)).toContain(
        'Must be from 1 to 90',
      ),
    );
    expect(document.activeElement).toBe(codex);
  });

  it('a creation without an answer is not said to have failed', async () => {
    const UNSURE =
      'The gateway did not answer. Your token may have been created. Open step 1 to go on.';
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    await app.user.click(step(2));
    await answer(HttpResponse.error());
    await waitFor(() => expect(said()).toBe(UNSURE));
    expect(screen.getByText(UNSURE, { ignore: '.sr-only' })).toBeTruthy();
    await app.user.click(step(1));
    expect(
      await screen.findByText('A token may have been created: look in My agents.'),
    ).toBeTruthy();
  });

  it('what does not work for the sake of the token says why', async () => {
    const app = open();
    await title('Welcome, Anna');
    expect(why('Skip the guide')).toBeNull();
    const answer = await beginToken(app);
    await app.user.click(step(2));
    expect(why('Skip the guide')).toBe('Your token is being created in step 1.');
    expect(why('Connect Jira')).toBe('Your token is being created in step 1.');
    await callComes(app);
    await app.user.click(step(3));
    await screen.findByRole('button', { name: 'Finish' });
    expect(why('Finish')).toBe('Your token is being created in step 1.');
    await answer();
    await waitFor(() => expect(why('Skip the guide')).toMatch(NOTE));
    expect(why('Finish')).toBeNull();
    await app.user.click(step(2));
    expect(why('Connect Jira')).toMatch(NOTE);
  });

  it('step 2 does not end the guide, nor lead away from it', async () => {
    serve({ catalog: 'ABCDEFGH'.split('').map((n) => row(n)) });
    serve({ connections: 'ABCDEFGH'.split('').map((n) => connection(n, 'missing')) });
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    await app.user.click(step(2));
    expect(screen.getByText(NOTE)).toBeTruthy();
    expect(disabled('Connect A')).toBe(true);
    await app.user.click(button('Connect A'));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('link', { name: 'See services' })).toBeNull();
    await callComes(app);
    await waitFor(() => expect(said()).toBe(`${CALLED} You can finish the guide in step 3.`));
    await app.user.click(button('Skip for now'));
    expect(heading()).toBe('Welcome, Anna');
    expect(expanded()).toEqual([3]);
    expect(said()).toBe(`${CALLED} Choose Finish to end the guide.`);
    expect(hasToken()).toBe(true);
  });

  it('Finish in step 3 says that it will be gone, and only then ends the guide', async () => {
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    await callComes(app);
    await waitFor(() => expect(said()).toBe(HELD));
    await app.user.click(step(3));
    expect(screen.getByText(WARNING)).toBeTruthy();
    await app.user.click(button('Finish'));
    await title('Your agent works');
    expect(hasToken()).toBe(false);
  });

  it('Finish does nothing while the token is created', async () => {
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    await callComes(app);
    // No button to choose is named while it does nothing.
    await waitFor(() => expect(said()).toBe(CALLED));
    await app.user.click(step(3));
    expect(said()).toBe(CALLED);
    expect(disabled('Finish')).toBe(true);
    await app.user.click(button('Finish'));
    expect(heading()).toBe('Welcome, Anna');
    await answer();
    await screen.findByText(WARNING);
    expect(said()).toBe(`${CALLED} Choose Finish to end the guide.`);
    expect(disabled('Finish')).toBe(false);
    expect(hasToken()).toBe(true);
  });

  it('the guide cannot be skipped before it is dismissed', async () => {
    const app = open();
    await title('Welcome, Anna');
    const answer = await beginToken(app);
    await app.user.click(button('Skip the guide'));
    await answer();
    await screen.findByText('The token is shown only once');
    expect(disabled('Skip the guide')).toBe(true);
    await app.user.click(button('Skip the guide'));
    expect(hasToken()).toBe(true);
    await app.user.click(button('Done'));
    expect(hasToken()).toBe(false);
    await app.user.click(button('Skip the guide'));
    await title('No agent connected yet');
  });

  it('requests that fail leave it where it is', async () => {
    const app = open();
    await title('Welcome, Anna');
    await createToken(app);
    for (const name of NAMES) answers[name] = () => errorResponse(400, 'invalid');
    await refresh(app, ...NAMES);
    await screen.findByText('The last check did not work. This page keeps trying.');
    expect(hasToken()).toBe(true);
    expect(expanded()).toEqual([1]);
  });
});

const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

const start = async () => {
  const app = open();
  await title('Welcome, Anna');
  await waitFor(() => expect(app.queryClient.isFetching()).toBe(0));
  return app;
};

/** Which lists were asked for in the next 11 s, and how often. */
const polled = async () => {
  asked = [];
  await pass(11_000);
  return Object.fromEntries([...new Set(asked)].map((n) => [n, count(n)]));
};

describe('polling', () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });

  it('asks for agents at step 1, for calls at step 3, and for nothing else', async () => {
    const app = await start();
    expect(await polled()).toEqual({ grants: 2, tokens: 2 });
    await app.user.click(step(2));
    expect(await polled()).toEqual({});
    await app.user.click(step(3));
    // No agent is known yet, and the step says so.
    expect(await polled()).toEqual({ grants: 2, tokens: 2, usage: 2 });
    serve({ grants: [grant('Claude Code')] });
    await pass(5_500);
    await waitFor(() => expect(screen.queryByText(/^Step 1 comes first/)).toBeNull());
    expect(await polled()).toEqual({ usage: 2 });
    await app.user.click(step(3));
    expect(await polled()).toEqual({});
  });

  it('stops while the tab is hidden, and goes on after an error', async () => {
    await start();
    act(() => focusManager.setFocused(false));
    expect(await polled()).toEqual({});
    answers.grants = broken;
    act(() => focusManager.setFocused(true));
    expect(Object.keys(await polled()).toSorted()).toEqual(expect.arrayContaining(['grants']));
    expect(heading()).toBe('Welcome, Anna');
    serve({ grants: [grant('Claude Code')] });
    await pass(5_500);
    await waitFor(() => expect(expanded()).toEqual([2]));
  });

  it('does not ask for programs the server does not have', async () => {
    answers.grants = () => errorResponse(404, 'not_found');
    const app = await start();
    expect(await polled()).toEqual({ tokens: 2 });
    await app.user.click(step(3));
    expect(await polled()).toEqual({ tokens: 2, usage: 2 });
  });

  const IDLE = 10 * 60_000;
  /** Not what only a screen reader gets, nor a closed step. */
  const SEEN_TEXT = { ignore: '.sr-only, [hidden] *' };
  const STOPPED = 'This page stopped looking after 10 minutes in which nobody used it.';

  /**
   * Nobody uses the page until it stops looking. The tab is hidden but for the last minute: to answer
   * every request of ten minutes, hundreds of them, takes too long on a busy machine.
   */
  const passUnused = async () => {
    act(() => focusManager.setFocused(false));
    await pass(IDLE - 60_000);
    act(() => focusManager.setFocused(true));
    asked = [];
    await pass(50_000);
    expect(asked).not.toEqual([]);
    await pass(16_000);
  };

  it('stops when nobody uses the page for ten minutes, and "Check now" goes on at once', async () => {
    const app = await start();
    await app.user.click(button(USE_TOKEN));
    const field = screen.getByLabelText('Name');
    await app.user.click(field);
    await pass(IDLE - 6_000);
    expect(await polled()).not.toEqual({});
    await waitFor(() => expect(screen.getByText(STOPPED, SEEN_TEXT)).toBeTruthy());
    expect(screen.queryByText('This page notices your agent by itself.')).toBeNull();
    expect(await polled()).toEqual({});
    // Told once, politely, and the focus is where it was.
    expect(said()).toBe(STOPPED);
    const visible = screen.getByText(STOPPED, SEEN_TEXT);
    expect(visible.closest('[role="status"], [role="alert"], [aria-live]')).toBeNull();
    expect(document.activeElement).toBe(field);

    asked = [];
    act(() => button('Check now').focus());
    await app.user.keyboard('{Enter}');
    await waitFor(() => expect(asked.toSorted()).toEqual(['grants', 'tokens']));
    expect(screen.queryByText(STOPPED)).toBeNull();
    expect(screen.getByText('This page notices your agent by itself.')).toBeTruthy();
    // The button is gone, the focus is not.
    expect(document.activeElement).toBe(
      document.getElementById(step(1).getAttribute('aria-controls')!),
    );
    expect(await polled()).toEqual({ grants: 2, tokens: 2 });
  });

  it('a token on the screen stays when the page stops looking', async () => {
    const app = await start();
    await createToken(app);
    await passUnused();
    await screen.findByText(STOPPED, SEEN_TEXT);
    expect(hasToken()).toBe(true);
    expect(await polled()).toEqual({});
    serve({ tokens: [token('laptop', SEEN)] });
    await app.user.click(button('Check now'));
    await waitFor(() => expect(said()).toBe('“laptop” is connected. Choose Next to go on.'));
    expect(hasToken()).toBe(true);
  });

  it('step 3 stops too, with an agent and without', async () => {
    serve({ connections: [connection('Jira', 'ready')] });
    const app = await start();
    await app.user.click(step(3));
    await passUnused();
    await screen.findByText(STOPPED, SEEN_TEXT);
    expect(screen.getByText('Step 1 comes first: connect your agent there.')).toBeTruthy();
    serve({ grants: [grant('Claude Code')] });
    await app.user.click(button('Check now'));
    await waitFor(() => expect(screen.queryByText(/^Step 1 comes first/)).toBeNull());
    await passUnused();
    await screen.findByText(STOPPED, SEEN_TEXT);
    expect(await polled()).toEqual({});
    serve({ usage: usage([{}]) });
    await app.user.click(button('Check now'));
    await title('Your agent works');
  });

  it('step 1 with an agent waits for nothing: it neither asks nor says that it stopped', async () => {
    const app = await start();
    await app.user.click(button(USE_TOKEN));
    await app.user.type(screen.getByLabelText('Name'), 'lap');
    serve({ grants: [grant('Claude Code')], connections: [connection('Jira', 'missing')] });
    await pass(5_500);
    await waitFor(() => expect(expanded()).toEqual([1, 2]));
    expect(await polled()).toEqual({});
    await pass(IDLE + 6_000);
    expect(said()).not.toContain('stopped looking');
    expect(screen.queryByText(STOPPED)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Check now' })).toBeNull();
    // The agent is removed elsewhere: the step waits for one again.
    serve({ grants: [] });
    await refresh(app, 'grants');
    await waitFor(() => expect(screen.queryByText('Claude Code is connected.')).toBeNull());
    expect(await polled()).toEqual({ grants: 2, tokens: 2 });
  });

  it('stops with the first call and on the ordinary Home', async () => {
    serve({ grants: [grant('Claude Code')], connections: [connection('Jira', 'ready')] });
    const app = await start();
    serve({ usage: usage([{}]) });
    await pass(5_500);
    await title('Your agent works');
    await waitFor(() => expect(app.queryClient.isFetching()).toBe(0));
    expect(await polled()).toEqual({});
    await app.user.click(button('Go to Home'));
    await title('Everything works');
    await waitFor(() => expect(app.queryClient.isFetching()).toBe(0));
    expect(await polled()).toEqual({});
  });
});

describe('leaving it', () => {
  it('is remembered for the person, who can go on', async () => {
    const first = open();
    await title('Welcome, Anna');
    await first.user.click(button('Skip the guide'));
    await title('No agent connected yet');
    expect(screen.getByText('You left the guide. You can go on with it at any time.')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Home' }));
    expect(await screen.findByRole('region', { name: 'Your agents' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Last 7 days' })).toBeNull();
    first.unmount();

    const other = open('u2');
    await title('Welcome, Anna');
    other.unmount();

    const { user } = open();
    await title('No agent connected yet');
    await user.click(button('Go on with the guide'));
    await title('Welcome, Anna');
    expect(localStorage).toHaveLength(0);
  });

  it.each([
    [[grant('Claude Code')], 'Your agent has not called anything yet'],
    [[grant('Claude Code'), grant('Codex')], 'Your agents have not called anything yet'],
  ])('with agents says that they made no call', async (grants, text) => {
    serve({ grants });
    const { user } = open();
    await title('Welcome, Anna');
    await user.click(button('Skip the guide'));
    await title(text);
  });

  it('the first call takes the offer away', async () => {
    serve({ grants: [grant('Claude Code')], connections: [connection('Jira', 'ready')] });
    const app = open();
    await title('Welcome, Anna');
    await app.user.click(button('Skip the guide'));
    await title('Your agent has not called anything yet');
    serve({ usage: usage([{}]) });
    await refresh(app, 'usage');
    await title('Everything works');
    expect(screen.queryByRole('button', { name: 'Go on with the guide' })).toBeNull();
  });

  it('works without storage', async () => {
    vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
      throw new DOMException('no', 'SecurityError');
    });
    const { user } = open('u-without-storage');
    await title('Welcome, Anna');
    await user.click(button('Skip the guide'));
    await title('No agent connected yet');
    await user.click(button('Go on with the guide'));
    await title('Welcome, Anna');
  });
});

it('names that others gave are shown with what is hidden in them', async () => {
  serve({
    grants: [grant('Cla\u200Bude')],
    catalog: [row('Ji\u200Bra')],
    connections: [{ ...connection('Ji\u200Bra', 'missing') }],
  });
  const { user } = open();
  await title('Welcome, Anna');
  expect(textOf(1)).toContain('ClaU+200Bude');
  expect(document.body.textContent).not.toContain('\u200B');
  await user.click(step(1));
  expect(screen.getByText(/^Cla/).textContent).toContain('U+200B');
});
