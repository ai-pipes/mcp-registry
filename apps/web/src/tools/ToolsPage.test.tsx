import type { CatalogServer, CatalogTool, ConnectionSummary } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { redirectTo } from '@/lib/navigate.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ToolsPage } from './ToolsPage.tsx';

vi.mock('@/lib/navigate.ts', () => ({ redirectTo: vi.fn() }));

const tool = (ref: string, over: Partial<CatalogTool> = {}): CatalogTool => ({
  ref,
  title: null,
  description: '',
  annotations: {},
  ...over,
});

const catalogRow = (slug: string, name: string, tools: CatalogTool[] = []): CatalogServer => ({
  slug,
  name,
  description: '',
  tools,
});

const connection = (
  slug: string,
  name: string,
  status: ConnectionSummary['status'],
  authKind: ConnectionSummary['authKind'] = 'oauth_user',
): ConnectionSummary => ({ server: slug, name, authKind, status });

const catalog: CatalogServer[] = [
  {
    ...catalogRow('gitea', 'Gitea', [
      tool('gitea.create_issue', { description: 'Create an issue' }),
      tool('gitea.delete_repo', { annotations: { destructiveHint: true } }),
      tool('gitea.list_repos', { annotations: { readOnlyHint: true } }),
    ]),
    description: 'Git hosting',
  },
  catalogRow('youtrack', 'YouTrack', [tool('youtrack.search')]),
  catalogRow('old', 'Old', [tool('old.read')]),
  catalogRow('grafana', 'Grafana'),
  catalogRow('jira', 'Jira', [tool('jira.find')]),
  catalogRow('docs', 'Docs', [tool('docs.read')]),
];

const connections: ConnectionSummary[] = [
  connection('gitea', 'Gitea', 'missing'),
  connection('youtrack', 'YouTrack', 'ready'),
  connection('old', 'Old', 'expired'),
  connection('grafana', 'Grafana', 'missing', 'pat_user'),
  connection('jira', 'Jira', 'ready', 'pat_user'),
];

type Answer = () => Response | Promise<Response>;
let answerCatalog: Answer;
let answerConnections: Answer;
const json =
  (body: CatalogServer[] | ConnectionSummary[]): Answer =>
  () =>
    HttpResponse.json(body);
const broken: Answer = () => errorResponse(500, 'internal');

beforeEach(() => {
  vi.mocked(redirectTo).mockClear();
  answerCatalog = json(catalog);
  answerConnections = json(connections);
  server.use(
    http.get('/api/catalog', () => answerCatalog()),
    http.get('/api/connections', () => answerConnections()),
  );
});

const open = (route = '/catalog', retry = 0) => renderWithApp(<ToolsPage />, { route, retry });
const openApp = (route: string) => {
  signIn();
  return renderWithApp(routes, { route });
};

const row = (name: string) => screen.findByRole('article', { name });
const button = (name: string | RegExp) => screen.getByRole('button', { name });
const names = () =>
  screen.queryAllByRole('article').map((r) => within(r).getByRole('heading').textContent);
const buttonsOf = async (name: string) =>
  within(await row(name))
    .queryAllByRole('button')
    .map((b) => b.getAttribute('aria-label') ?? b.textContent);
const results = () => screen.getByRole('region', { name: 'Results' });
const searchField = () => screen.getByRole('searchbox', { name: 'Find a tool or a service' });

/** The full names of the tools on screen. */
const refs = () =>
  screen.getAllByRole('listitem').map((item) => item.querySelector('code')?.textContent);

/** An answer that waits until the test sends one. */
function held() {
  let send!: (res: Response) => void;
  const response = new Promise<Response>((resolve) => (send = resolve));
  return { answer: () => response, send };
}

describe('the list of services', () => {
  it('shows what each service is, its state and its actions', async () => {
    open();
    expect(await screen.findByRole('heading', { level: 1, name: 'Tools' })).toBeTruthy();
    expect(screen.getByText(/Agents act under your name/)).toBeTruthy();
    const gitea = await row('Gitea');
    expect(within(gitea).getByText('gitea')).toBeTruthy();
    expect(within(gitea).getByText('Git hosting')).toBeTruthy();
    expect(names()).toEqual(['Gitea', 'YouTrack', 'Old', 'Grafana', 'Jira', 'Docs']);
    expect(screen.getAllByText('Connected')).toHaveLength(2);
    expect(screen.getAllByText('Not connected')).toHaveLength(2);
    expect(screen.getByText('Sign-in expired')).toBeTruthy();
    expect(within(await row('Docs')).getByText('Works right away')).toBeTruthy();
    expect(screen.getByText('6 services')).toBeTruthy();
  });

  it.each([
    ['Gitea', ['Connect Gitea', '3 tools, Gitea']],
    ['YouTrack', ['Sign in again to YouTrack', 'Disconnect YouTrack', '1 tool, YouTrack']],
    ['Old', ['Sign in again to Old', 'Disconnect Old', '1 tool, Old']],
    ['Grafana', ['Connect Grafana']],
    ['Jira', ['Replace the token for Jira', 'Disconnect Jira', '1 tool, Jira']],
    ['Docs', ['1 tool, Docs']],
  ])('%s has the buttons of its state, each with its name', async (name, expected) => {
    open();
    expect(await buttonsOf(name)).toEqual(expected);
  });

  it('opens the tools by their number, with what each may do', async () => {
    const { user } = open();
    await row('Gitea');
    expect(screen.queryByText('gitea.create_issue')).toBeNull();
    const toggle = button('3 tools, Gitea');
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    await user.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    const items = within(await row('Gitea')).getAllByRole('listitem');
    expect(items.map((i) => i.textContent)).toEqual([
      'gitea.create_issueCreate an issueMay make changes',
      'gitea.delete_repoCan delete data',
      'gitea.list_reposOnly reads',
    ]);
    await user.click(toggle);
    expect(screen.queryByText('gitea.create_issue')).toBeNull();
  });

  it('a service without tools says so', async () => {
    open();
    expect(within(await row('Grafana')).getByText('No tools')).toBeTruthy();
  });

  it('a service the catalog does not have yet says nothing about its tools', async () => {
    answerCatalog = json([]);
    open();
    const gitea = await row('Gitea');
    expect(gitea.textContent).not.toMatch(/tool/i);
    expect(await buttonsOf('Gitea')).toEqual(['Connect Gitea']);
  });

  it('shows ten tools of a service at a time', async () => {
    const tools = Array.from({ length: 23 }, (_, i) => tool(`big.tool_${i + 1}`));
    answerCatalog = json([catalogRow('big', 'Big', tools)]);
    answerConnections = json([]);
    const { user, router } = open();
    await row('Big');
    await user.click(button('23 tools, Big'));
    expect(refs()).toEqual(tools.slice(0, 10).map((x) => x.ref));
    const pages = within(screen.getByRole('navigation', { name: 'Pages of Big tools' }));
    await user.click(pages.getByRole('button', { name: 'Next' }));
    await user.click(pages.getByRole('button', { name: 'Next' }));
    expect(refs()).toEqual(tools.slice(20).map((x) => x.ref));
    expect(router.state.location.search).toBe('');
    // Another search starts from its own first page.
    await user.type(searchField(), 'tool_');
    expect(refs()).toEqual(tools.slice(0, 10).map((x) => x.ref));
  });

  it('writes a large number of tools with a separator, whole and found', async () => {
    const tools = Array.from({ length: 1204 }, (_, i) => tool(`big.tool_${i + 1}`));
    answerCatalog = json([catalogRow('big', 'Big', tools)]);
    answerConnections = json([]);
    const { user } = open();
    await row('Big');
    expect(button('1,204 tools, Big')).toBeTruthy();
    await user.type(searchField(), 'tool_1');
    // tool_1, tool_10 to 19, 100 to 199 and 1000 to 1204.
    await waitFor(() => expect(button('316 of 1,204 tools, Big')).toBeTruthy());
  });

  it('shows ten services at a time and keeps the page in the address', async () => {
    const many = Array.from({ length: 12 }, (_, i) => catalogRow(`s${i + 1}`, `Service ${i + 1}`));
    answerCatalog = json(many);
    answerConnections = json([]);
    const { user, router } = open();
    await row('Service 1');
    expect(names()).toHaveLength(10);
    expect(screen.getByText('1–10 of 12')).toBeTruthy();
    await user.click(button('Next'));
    await waitFor(() => expect(names()).toEqual(['Service 11', 'Service 12']));
    expect(router.state.location.search).toBe('?page=2');
  });

  it('says when there are no services at all', async () => {
    answerCatalog = json([]);
    answerConnections = json([]);
    open();
    expect(await screen.findByText('No services yet')).toBeTruthy();
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('search and filter', () => {
  it('a found tool opens its service and is listed alone', async () => {
    const { user, router } = open();
    await row('Gitea');
    await user.type(searchField(), 'create');
    await waitFor(() => expect(names()).toEqual(['Gitea']));
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
    expect(screen.getByText('gitea.create_issue')).toBeTruthy();
    expect(button('1 of 3 tools, Gitea').getAttribute('aria-expanded')).toBe('true');
    expect(router.state.location.search).toBe('?q=create');
    await user.click(button('1 of 3 tools, Gitea'));
    expect(screen.queryByText('gitea.create_issue')).toBeNull();
    // The next search opens it again.
    await user.type(searchField(), '_');
    expect(await screen.findByText('gitea.create_issue')).toBeTruthy();
  });

  it.each(['close', 'open'])('a hand-made %s is forgotten with its search', async (way) => {
    // A search that finds tools opens the service; one that finds the service leaves it closed.
    const [q, name] =
      way === 'close' ? ['create', '1 of 3 tools, Gitea'] : ['git', '3 tools, Gitea'];
    const { user } = open(`/catalog?q=${q}`);
    await row('Gitea');
    const byItself = String(way === 'close');
    expect(button(name).getAttribute('aria-expanded')).toBe(byItself);
    await user.click(button(name));
    expect(button(name).getAttribute('aria-expanded')).toBe(String(way === 'open'));
    await user.clear(searchField());
    await waitFor(() => expect(names()).toHaveLength(6));
    expect(button('3 tools, Gitea').getAttribute('aria-expanded')).toBe('false');
    await user.type(searchField(), q);
    await waitFor(() => expect(names()).toEqual(['Gitea']));
    expect(button(name).getAttribute('aria-expanded')).toBe(byItself);
  });

  it('a found service stays closed', async () => {
    open('/catalog?q=gitea');
    await row('Gitea');
    expect(names()).toEqual(['Gitea']);
    expect(button('3 tools, Gitea').getAttribute('aria-expanded')).toBe('false');
  });

  it('nothing found offers to clear, and the focus stays in the list', async () => {
    const { user, router } = open();
    await row('Gitea');
    await user.type(searchField(), 'zzz');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    await user.click(button('Clear filters'));
    await row('Gitea');
    expect(router.state.location.search).toBe('');
    expect(document.activeElement).toBe(results());
  });

  it.each([
    ['ready', ['YouTrack', 'Jira', 'Docs']],
    ['need', ['Gitea', 'Old', 'Grafana']],
    ['other', ['Gitea', 'YouTrack', 'Old', 'Grafana', 'Jira', 'Docs']],
  ])('?show=%s', async (show, expected) => {
    open(`/catalog?show=${show}`);
    await row(expected[0]!);
    expect(names()).toEqual(expected);
  });

  it('the filter is chosen on the page and kept in the address', async () => {
    const { user, router } = open();
    await row('Gitea');
    await user.click(screen.getByRole('combobox', { name: 'Show' }));
    await user.click(await screen.findByRole('option', { name: 'Needs sign-in' }));
    await waitFor(() => expect(names()).toEqual(['Gitea', 'Old', 'Grafana']));
    expect(router.state.location.search).toBe('?show=need');
  });
});

describe('the region of the results', () => {
  it('holds the services and their pages, not the search and the filter', async () => {
    open();
    await row('Gitea');
    const region = within(results());
    expect(region.getAllByRole('article')).toHaveLength(6);
    expect(region.getByText('6 services')).toBeTruthy();
    expect(region.queryByRole('searchbox')).toBeNull();
    expect(region.queryByRole('combobox')).toBeNull();
    expect(searchField()).toBeTruthy();
  });

  it('is the same one from the loading to the list', async () => {
    const answer = held();
    answerCatalog = answer.answer;
    open();
    const region = await screen.findByRole('region', { name: 'Results' });
    expect(within(region).getByText('Loading…')).toBeTruthy();
    answer.send(HttpResponse.json(catalog));
    await row('Gitea');
    expect(results()).toBe(region);
  });
});

describe('signing in', () => {
  const url = 'https://gitea.example.com/login/oauth/authorize?x=1';

  it('"Connect" explains, starts the flow and sends the browser to the returned url', async () => {
    let called = false;
    server.use(
      http.post('/api/connections/gitea/start', () => {
        called = true;
        return HttpResponse.json({ url });
      }),
    );
    const { user } = open();
    await row('Gitea');
    await user.click(button('Connect Gitea'));
    expect(await screen.findByRole('heading', { name: 'Sign in to Gitea' })).toBeTruthy();
    expect(called).toBe(false);
    await user.click(button('Continue to Gitea'));
    await waitFor(() => expect(redirectTo).toHaveBeenCalledWith(url));
    expect(called).toBe(true);
  });

  it('a start failure is told', async () => {
    server.use(
      http.post('/api/connections/gitea/start', () => errorResponse(400, 'invalid_auth_kind')),
    );
    const { user } = open();
    await row('Gitea');
    await user.click(button('Connect Gitea'));
    await user.click(await screen.findByRole('button', { name: 'Continue to Gitea' }));
    expect((await screen.findByRole('alert')).textContent).toContain('Connection failed');
    expect(redirectTo).not.toHaveBeenCalled();
  });

  it.each([
    ['Sign in again to Old', 'Sign in to Old again'],
    ['Sign in again to YouTrack', 'Sign in to YouTrack again'],
    ['Connect Grafana', 'Connect Grafana'],
    ['Replace the token for Jira', 'Replace the token for Jira'],
  ])('"%s" opens "%s"', async (action, title) => {
    const { user } = open();
    await row('Gitea');
    await user.click(button(action));
    expect(await screen.findByRole('heading', { name: title })).toBeTruthy();
  });

  it('a token is sent, told as saved and forgotten', async () => {
    let body: unknown;
    server.use(
      http.put('/api/connections/grafana/pat', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await row('Grafana');
    await user.click(button('Connect Grafana'));
    await user.type(await screen.findByLabelText('Your Grafana token'), 'typed-value{Enter}');
    await waitFor(() => expect(body).toEqual({ token: 'typed-value' }));
    expect(await screen.findByText('Token for Grafana saved')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await user.click(button('Connect Grafana'));
    expect(await screen.findByLabelText('Your Grafana token')).toHaveProperty('value', '');
  });

  it('a refetch that fails, or takes the service away, leaves the typed token', async () => {
    const { user, queryClient } = open('/catalog?show=need');
    const again = () => act(() => queryClient.invalidateQueries({ queryKey: ['connections'] }));
    await row('Grafana');
    await user.click(button('Connect Grafana'));
    const token = await screen.findByLabelText('Your Grafana token');
    await user.type(token, 'abc');
    answerConnections = broken;
    await again();
    // Behind the dialog, so hidden from the accessibility tree.
    expect(await screen.findByText('Your sign-ins may be out of date')).toBeTruthy();
    answerConnections = json([connection('gitea', 'Gitea', 'missing')]);
    await again();
    await waitFor(() => expect(screen.queryByText('Your sign-ins may be out of date')).toBeNull());
    expect(screen.queryByRole('article', { name: 'Grafana', hidden: true })).toBeNull();
    expect(token.isConnected).toBe(true);
    expect(token).toHaveProperty('value', 'abc');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(document.activeElement).toBe(results()));
  });

  it('the focus stays on the page when the connected service leaves the filter', async () => {
    const refresh = held();
    server.use(
      http.put('/api/connections/grafana/pat', () => {
        answerConnections = refresh.answer;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = openApp('/catalog?show=need');
    await row('Grafana');
    await user.click(button('Connect Grafana'));
    await user.type(await screen.findByLabelText('Your Grafana token'), 't{Enter}');
    await waitFor(() => expect(document.activeElement).toBe(button('Connect Grafana')));
    refresh.send(HttpResponse.json([connection('grafana', 'Grafana', 'ready', 'pat_user')]));
    await waitFor(() => expect(screen.queryByRole('article', { name: 'Grafana' })).toBeNull());
    expect(document.activeElement).toBe(results());
    expect(screen.getByRole('main').contains(document.activeElement)).toBe(true);
  });
});

const confirm = async () =>
  within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Disconnect' });

describe('the focus on what a refresh takes away', () => {
  it('goes to the list from a button of a service that stays', async () => {
    const { queryClient } = open();
    await row('Jira');
    button('Disconnect Jira').focus();
    answerConnections = json([connection('jira', 'Jira', 'missing', 'pat_user')]);
    await act(() => queryClient.invalidateQueries({ queryKey: ['connections'] }));
    await waitFor(() => expect(screen.queryByText('Disconnect')).toBeNull());
    expect(document.activeElement).toBe(results());
  });

  it('goes to the list from the pages of the tools when one page is enough', async () => {
    const tools = Array.from({ length: 11 }, (_, i) => tool(`big.tool_${i + 1}`));
    answerCatalog = json([catalogRow('big', 'Big', tools)]);
    const { user, queryClient } = open();
    await row('Big');
    await user.click(button('11 tools, Big'));
    await user.click(button('Next'));
    answerCatalog = json([catalogRow('big', 'Big', tools.slice(0, 10))]);
    await act(() => queryClient.invalidateQueries({ queryKey: ['catalog'] }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Next' })).toBeNull());
    expect(refs()).toHaveLength(10);
    expect(document.activeElement).toBe(results());
  });

  it('goes to the list from the pages of the tools of a service that goes', async () => {
    const tools = Array.from({ length: 11 }, (_, i) => tool(`big.tool_${i + 1}`));
    answerCatalog = json([...catalog, catalogRow('big', 'Big', tools)]);
    const { user, queryClient } = open();
    await row('Big');
    await user.click(button('11 tools, Big'));
    await user.click(button('Next'));
    answerCatalog = json(catalog);
    await act(() => queryClient.invalidateQueries({ queryKey: ['catalog'] }));
    await waitFor(() => expect(screen.queryByRole('article', { name: 'Big' })).toBeNull());
    expect(document.activeElement).toBe(results());
  });
});

describe('disconnecting', () => {
  it.each(['YouTrack', 'Old'])('asks first, then disconnects %s', async (name) => {
    const slug = name.toLowerCase();
    let deleted = 0;
    server.use(
      http.delete(`/api/connections/${slug}`, () => {
        deleted += 1;
        answerConnections = json([connection(slug, name, 'missing')]);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await row(name);
    await user.click(button(`Disconnect ${name}`));
    const ok = await confirm();
    expect(screen.getByText(`Disconnect ${name}?`)).toBeTruthy();
    expect(screen.getByText('Saved credentials will be deleted.')).toBeTruthy();
    expect(deleted).toBe(0);
    await user.click(ok);
    expect(await screen.findByText(`${name} disconnected`)).toBeTruthy();
    expect(deleted).toBe(1);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(await within(await row(name)).findByText('Not connected')).toBeTruthy();
    // Its button is gone.
    await waitFor(() => expect(document.activeElement).toBe(results()));
  });

  it('ends with the answer and does not wait for the list', async () => {
    const refresh = held();
    server.use(
      http.delete('/api/connections/jira', () => {
        answerConnections = refresh.answer;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await row('Jira');
    await user.click(button('Disconnect Jira'));
    await user.click(await confirm());
    expect(await screen.findByText('Jira disconnected')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(button('Disconnect Jira')));
    refresh.send(HttpResponse.json([connection('jira', 'Jira', 'missing', 'pat_user')]));
    expect(await screen.findByRole('button', { name: 'Connect Jira' })).toBeTruthy();
    expect(document.activeElement).toBe(results());
  });

  it('a refusal is shown in the question and forgotten with it', async () => {
    server.use(http.delete('/api/connections/jira', () => errorResponse(500, 'internal')));
    const { user } = open();
    await row('Jira');
    await user.click(button('Disconnect Jira'));
    await user.click(await confirm());
    const dialog = await screen.findByRole('alertdialog');
    expect(await within(dialog).findByRole('alert')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(button('Disconnect Jira')));
    await user.click(button('Disconnect Jira'));
    expect(within(await screen.findByRole('alertdialog')).queryByRole('alert')).toBeNull();
  });

  it('an error after the change was made shows the new state and stays in the question', async () => {
    server.use(
      http.delete('/api/connections/jira', () => {
        answerConnections = json([connection('jira', 'Jira', 'missing', 'pat_user')]);
        return errorResponse(500, 'internal');
      }),
    );
    const { user } = open();
    await row('Jira');
    await user.click(button('Disconnect Jira'));
    await user.click(await confirm());
    const dialog = await screen.findByRole('alertdialog');
    expect(await within(dialog).findByRole('alert')).toBeTruthy();
    // Behind the question, so hidden from the accessibility tree.
    const jira = screen.getByRole('article', { name: 'Jira', hidden: true });
    expect(await within(jira).findByText('Not connected')).toBeTruthy();
    expect(within(dialog).getByRole('alert')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(document.activeElement).toBe(results()));
  });
});

describe('back from the service', () => {
  it('?connected= shows a success toast and leaves the rest of the address', async () => {
    const { router } = open('/catalog?connected=gitea&q=git&show=need&page=1');
    expect(await screen.findByText('Gitea connected')).toBeTruthy();
    await waitFor(() => expect(router.state.location.search).toBe('?q=git&show=need&page=1'));
  });

  it('?connected= with an unknown server shows no toast and is cleaned', async () => {
    const { router } = open('/catalog?connected=%3Cscript%3Eevil');
    await row('Gitea');
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(screen.queryByText(/evil/)).toBeNull();
    expect(document.querySelector('[data-type="success"]')).toBeNull();
  });

  it('?connected= is cleaned even when the list request fails', async () => {
    answerConnections = broken;
    const { router } = open('/catalog?connected=gitea');
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(document.querySelector('[data-type="success"]')).toBeNull();
  });

  it('?error= shows its text once and leaves the rest of the address', async () => {
    const { router } = open('/catalog?error=denied&q=git&show=need');
    expect((await screen.findByRole('alert')).textContent).toContain('You declined');
    await waitFor(() => expect(router.state.location.search).toBe('?q=git&show=need'));
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it.each([
    ['unauthenticated', 'Your session expired'],
    ['denied', 'You declined the connection'],
    ['invalid_state', 'The connection attempt expired'],
    ['not_found', 'not available to you'],
    ['invalid_auth_kind', 'does not use an OAuth connection'],
    ['exchange_failed', 'The provider refused the connection'],
    // The gateway, not the provider.
    ['internal', 'Internal gateway error'],
    ['__proto__', 'The provider refused the connection'],
    ['constructor', 'The provider refused the connection'],
  ])('?error=%s', async (code, text) => {
    open(`/catalog?error=${code}`);
    expect((await screen.findByRole('alert')).textContent).toContain(text);
  });
});

describe('/connections', () => {
  it('carries an error over, and nothing else', async () => {
    const { router } = openApp('/connections?error=denied&q=zzz&show=ready&page=3');
    expect((await screen.findByRole('alert')).textContent).toContain('You declined');
    await row('Gitea');
    expect(router.state.location.pathname).toBe('/catalog');
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('carries a connected service over', async () => {
    const { router } = openApp('/connections?connected=gitea');
    expect(await screen.findByText('Gitea connected')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/catalog');
    await waitFor(() => expect(router.state.location.search).toBe(''));
  });

  it.each([
    ['a service to connect', [connection('gitea', 'Gitea', 'missing')], '?show=need'],
    ['an expired sign-in', [connection('gitea', 'Gitea', 'expired')], '?show=need'],
    ['every service ready', [connection('gitea', 'Gitea', 'ready')], ''],
    ['no connections', [], ''],
  ])('with %s', async (_, rows, search) => {
    answerConnections = json(rows);
    const { router } = openApp('/connections');
    await row('Gitea');
    expect(router.state.location.pathname).toBe('/catalog');
    expect(router.state.location.search).toBe(search);
  });

  it('waits for the list, and leads to the whole list when it fails', async () => {
    const answer = held();
    answerConnections = answer.answer;
    const { router } = openApp('/connections');
    expect(await screen.findByRole('heading', { level: 1, name: 'Tools' })).toBeTruthy();
    expect(screen.getByText('Loading…')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/connections');
    answerConnections = broken;
    answer.send(errorResponse(500, 'internal'));
    await row('Gitea');
    expect(router.state.location.pathname).toBe('/catalog');
    expect(router.state.location.search).toBe('');
  });

  it('Back does not return to it', async () => {
    const { router } = openApp('/nowhere');
    await screen.findByRole('banner');
    await act(() => router.navigate('/connections'));
    await row('Gitea');
    expect(router.state.location.pathname).toBe('/catalog');
    await act(() => router.navigate(-1));
    await waitFor(() => expect(router.state.location.pathname).toBe('/nowhere'));
  });
});

const settled = (queryClient: ReturnType<typeof open>['queryClient'], key: string) =>
  waitFor(() => expect(queryClient.getQueryState([key])?.status).toBe('success'));

/** The quiet lines of the page itself, not those of the list. */
const notes = () => screen.getAllByRole('status').filter((status) => !results().contains(status));

describe('what is still being loaded', () => {
  it.each([
    ['connections', 'Still loading your sign-ins…', 'Your sign-ins could not be loaded'],
    ['catalog', 'Still loading the tools…', 'The tools could not be loaded'],
  ])('%s: is told once, then gives way to the answer', async (key, text, failed) => {
    const first = held();
    if (key === 'catalog') answerCatalog = first.answer;
    else answerConnections = first.answer;
    open('/catalog', 3);
    await screen.findByText('Loading…');
    // There before its text, or the text may not be announced.
    const [note, ...others] = notes();
    expect(others).toEqual([]);
    expect(note!.textContent).toBe('');
    first.send(errorResponse(500, 'internal'));
    expect(await screen.findByText(text)).toBe(note);
    await row('Gitea');
    expect(notes()).toEqual([note]);
    expect(screen.queryByRole('alert')).toBeNull();
    if (key === 'catalog') answerCatalog = json(catalog);
    else answerConnections = json(connections);
    await waitFor(() => expect(note!.textContent).toBe(''));
    expect(notes()).toEqual([note]);
    expect(screen.queryByText(failed)).toBeNull();
  });

  it('gives way to the error', async () => {
    answerConnections = broken;
    const { user } = open('/catalog', 1);
    expect(await screen.findByText('Still loading your sign-ins…')).toBeTruthy();
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Your sign-ins could not be loaded');
    expect(screen.queryByText(/Still loading/)).toBeNull();
    // Nor beside the message while it is tried again.
    let calls = 0;
    answerConnections = () => {
      calls += 1;
      return errorResponse(500, 'internal');
    };
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(calls).toBe(2));
    expect(screen.queryByText(/Still loading/)).toBeNull();
  });

  it('is not told when nothing has failed, however slow an answer is', async () => {
    const slow = held();
    answerConnections = slow.answer;
    const told: (string | null)[] = [];
    const watch = new MutationObserver(() => told.push(document.body.textContent));
    watch.observe(document.body, { childList: true, characterData: true, subtree: true });
    const { queryClient } = open('/catalog', 3);
    await settled(queryClient, 'catalog');
    await act(async () => {});
    slow.send(HttpResponse.json(connections));
    await row('Gitea');
    watch.disconnect();
    expect(told.length).toBeGreaterThan(0);
    expect(told.filter((text) => text?.includes('Still loading'))).toEqual([]);
  });

  it('comes after its place also on a page opened while the request is made again', async () => {
    signIn();
    answerConnections = broken;
    const { router } = renderWithApp(routes, { route: '/catalog', retry: 3 });
    await screen.findByText('Still loading your sign-ins…');
    await act(() => router.navigate('/nowhere'));
    expect(screen.queryByText('Still loading your sign-ins…')).toBeNull();
    const changed: Node[] = [];
    const watch = new MutationObserver((records) => changed.push(...records.map((r) => r.target)));
    watch.observe(document.body, { childList: true, characterData: true, subtree: true });
    await act(() => router.navigate('/catalog'));
    const note = await screen.findByText('Still loading your sign-ins…');
    watch.disconnect();
    // The text was put into an element that was on the page.
    expect(changed).toContain(note);
  });
});

describe('while a failed request is made again', () => {
  it('the services are listed without a state until the sign-ins come', async () => {
    answerConnections = broken;
    open('/catalog', 3);
    await row('Gitea');
    expect(names()).toHaveLength(6);
    expect(await buttonsOf('Gitea')).toEqual(['3 tools, Gitea']);
    expect(screen.queryByText('Works right away')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    answerConnections = json(connections);
    expect(await screen.findByText('Works right away')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('the sign-ins are listed until the tools come', async () => {
    answerCatalog = broken;
    open('/catalog', 3);
    await row('Gitea');
    expect(names()).toEqual(connections.map((c) => c.name));
    expect(await buttonsOf('Gitea')).toEqual(['Connect Gitea']);
    expect(screen.queryByRole('alert')).toBeNull();
    answerCatalog = json(catalog);
    expect(await screen.findByRole('button', { name: '3 tools, Gitea' })).toBeTruthy();
  });

  it.each(['catalog', 'connections'])(
    'an empty answer of %s is not the whole list',
    async (key) => {
      let failed = 0;
      const failing = () => {
        failed += 1;
        return errorResponse(500, 'internal');
      };
      answerCatalog = key === 'catalog' ? json([]) : failing;
      answerConnections = key === 'connections' ? json([]) : failing;
      const { queryClient } = open('/catalog', 3);
      await settled(queryClient, key);
      // The second attempt: the page has long shown the first failure.
      await waitFor(() => expect(failed).toBe(2));
      expect(within(results()).getByText('Loading…')).toBeTruthy();
      expect(screen.queryByText('No services yet')).toBeNull();
    },
  );

  it.each(['catalog', 'connections'])('a slow answer after %s is waited for', async (key) => {
    const slow = held();
    if (key === 'catalog') answerConnections = slow.answer;
    else answerCatalog = slow.answer;
    const { queryClient } = open('/catalog', 3);
    await settled(queryClient, key);
    await act(async () => {});
    expect(names()).toEqual([]);
    expect(screen.getByText('Loading…')).toBeTruthy();
    slow.send(HttpResponse.json(key === 'catalog' ? connections : catalog));
    expect(within(await row('Docs')).getByText('Works right away')).toBeTruthy();
  });
});

describe('when a request fails', () => {
  it('without the sign-ins the services are listed without a state', async () => {
    answerConnections = broken;
    const { user } = open('/catalog?show=need');
    const docs = await row('Docs');
    expect(names()).toHaveLength(6);
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('Your sign-ins could not be loaded');
    expect(within(docs).queryByText('Works right away')).toBeNull();
    expect(await buttonsOf('Gitea')).toEqual(['3 tools, Gitea']);
    // A new try keeps the list and the message until it ends.
    const again = held();
    answerConnections = again.answer;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(names()).toHaveLength(6);
    expect(screen.getByText('Your sign-ins could not be loaded')).toBeTruthy();
    again.send(HttpResponse.json(connections));
    await waitFor(() => expect(names()).toEqual(['Gitea', 'Old', 'Grafana']));
    expect(screen.queryByRole('alert')).toBeNull();
    // The button of the message had the focus.
    expect(document.activeElement).toBe(results());
  });

  it('without the catalog the sign-ins are listed with their actions', async () => {
    answerCatalog = broken;
    const { user } = open();
    await row('Gitea');
    expect(names()).toEqual(connections.map((c) => c.name));
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('The tools could not be loaded');
    expect(screen.queryByText('No tools')).toBeNull();
    expect(await buttonsOf('Gitea')).toEqual(['Connect Gitea']);
    expect(await buttonsOf('Jira')).toEqual(['Replace the token for Jira', 'Disconnect Jira']);
    answerCatalog = json(catalog);
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('button', { name: '3 tools, Gitea' })).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('without both it does not say that there are no services', async () => {
    answerCatalog = broken;
    answerConnections = broken;
    open();
    expect(await screen.findByText('The tools could not be loaded')).toBeTruthy();
    expect(screen.getByText('Your sign-ins could not be loaded')).toBeTruthy();
    expect(screen.queryByText('No services yet')).toBeNull();
  });

  it('an old failure is not shown over cached data while it is asked again', async () => {
    const { queryClient, router } = openApp('/catalog');
    await row('Gitea');
    await act(() => router.navigate('/nowhere'));
    answerCatalog = broken;
    await act(() => queryClient.refetchQueries({ queryKey: ['catalog'], type: 'all' }));
    expect(queryClient.getQueryState(['catalog'])?.status).toBe('error');
    const again = held();
    answerCatalog = again.answer;
    await act(() => router.navigate('/catalog'));
    await row('Gitea');
    expect(screen.queryByRole('alert')).toBeNull();
    again.send(errorResponse(500, 'internal'));
    expect((await screen.findByRole('alert')).textContent).toContain('may be out of date');
    expect(names()).toHaveLength(6);
  });

  it('sign-ins the person may no longer read do not stay', async () => {
    const { queryClient } = open();
    await row('Gitea');
    answerConnections = () => errorResponse(403, 'forbidden');
    await act(() => queryClient.invalidateQueries({ queryKey: ['connections'] }));
    expect(await screen.findByText('Your sign-ins could not be loaded')).toBeTruthy();
    expect(await buttonsOf('Jira')).toEqual(['1 tool, Jira']);
  });
});
