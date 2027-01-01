import { CreateServerRequest, type ServerView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { routes } from '@/app/routes.tsx';
import { cached } from '../../../test/cached.ts';
import { serverView, userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server, signIn } from '../../../test/msw/handlers.ts';
import { isOff } from '../../../test/serverGateway.tsx';
import { renderWithApp } from '../../../test/setup.ts';

const ME = '33333333-3333-4333-8333-333333333333';
const ANNA = '11111111-1111-4111-8111-111111111111';
const ADDRESS = 'https://yt.example.com/mcp';
const TYPED = 'typed-value-1';
const TITLES = {
  address: 'Step 1 of 3: Where is the server?',
  signIn: 'Step 2 of 3: How do people sign in to it?',
  access: 'Step 3 of 3: Who can use it?',
};

const field = (name: string) => screen.getByLabelText<HTMLInputElement>(name);
const button = (name: string) => screen.getByRole('button', { name });
const radio = (name: string) => screen.getByRole('radio', { name });
const at = (step: keyof typeof TITLES) =>
  screen.findByRole('heading', { level: 2, name: TITLES[step] });
const errorOf = (name: string) => {
  const input = field(name);
  if (input.getAttribute('aria-invalid') !== 'true') return null;
  const id = input.getAttribute('aria-describedby')?.split(' ')[0] ?? '';
  return document.getElementById(id)?.textContent;
};

/** The page in the whole app, over a gateway that adds what it is sent. */
async function mount({ view = {} }: { view?: Partial<ServerView> } = {}) {
  signIn('admin', ME);
  const sent: CreateServerRequest[] = [];
  const there = new Map<string, ServerView>();
  server.use(
    http.get('/api/groups/known', () => HttpResponse.json(['local:ops', 'mcp-users'])),
    http.get('/api/groups', () => HttpResponse.json([])),
    http.get('/api/users', () => HttpResponse.json([userSummary({ id: ANNA, name: 'Anna' })])),
    http.get('/api/servers', () => HttpResponse.json([...there.values()])),
    http.get('/api/servers/:slug', ({ params }) => {
      const found = there.get(String(params['slug']));
      return found ? HttpResponse.json(found) : errorResponse(404, 'not_found');
    }),
    http.get('/api/servers/:slug/tools', () => HttpResponse.json([])),
    http.post('/api/servers', async ({ request }) => {
      const body = CreateServerRequest.parse(await request.json());
      sent.push(body);
      const { slug, name } = body;
      const added = serverView({ slug, name, ...view });
      there.set(slug, added);
      return HttpResponse.json(added, { status: 201 });
    }),
  );
  const app = renderWithApp(routes, { route: '/admin/servers/new' });
  await at('address');
  return { ...app, sent, there };
}
type App = Awaited<ReturnType<typeof mount>>;

/** Answers the next requests for a new server in turn; then the gateway does. */
function answer(...answers: (() => Response | Promise<Response>)[]) {
  const left = [...answers];
  server.use(http.post('/api/servers', () => left.shift()?.()));
}

async function fill({ user }: App, name: string, value: string) {
  await user.clear(field(name));
  if (value !== '') await user.type(field(name), value);
}
const press = ({ user }: App, name: string) => user.click(button(name));

async function toSignIn(app: App, name = 'YouTrack') {
  await fill(app, 'Address', ADDRESS);
  await fill(app, 'Name', name);
  await press(app, 'Continue');
  await at('signIn');
}
async function toAccess(app: App, kind = 'No sign-in') {
  await toSignIn(app);
  await app.user.click(radio(kind));
  if (kind === 'A shared key') await app.user.type(field('Key'), TYPED);
  await press(app, 'Continue');
  await at('access');
}
const add = (app: App) => press(app, 'Add the server');
const where = ({ router }: App) => router.state.location.pathname;
const arrived = (app: App, slug = 'youtrack') =>
  waitFor(() => expect(where(app)).toBe(`/admin/servers/${slug}`));

const hint = (text: string) => screen.getByText(text);

async function some() {
  const app = await mount();
  await toAccess(app);
  await app.user.click(radio('Only some groups and people'));
  return app;
}
const groups = () => screen.getByRole('combobox', { name: 'Groups' });
const people = () => screen.getByRole('combobox', { name: 'People' });
const sentAccess = async (app: App) => {
  await arrived(app);
  return app.sent[0]?.access;
};

const lost = () => HttpResponse.error();
const told = async () => (await screen.findByRole('alert')).textContent;

/** Presses the button, with the answer held. */
async function held(app: App) {
  let release!: (answer: Response) => void;
  const asked: string[] = [];
  server.use(
    http.post('/api/servers', () => {
      asked.push('add');
      return new Promise<Response>((resolve) => (release = resolve));
    }),
  );
  await app.user.dblClick(button('Add the server'));
  await waitFor(() => expect(asked.length).toBeGreaterThan(0));
  return { asked, release: (body: Response) => release(body) };
}
const added = (over: Partial<ServerView> = {}) =>
  HttpResponse.json(serverView({ slug: 'youtrack', name: 'YouTrack', ...over }), {
    status: 201,
  });

/** The sign-in step after an attempt with a key that failed. */
async function afterKeyFailed() {
  const app = await mount();
  await toAccess(app, 'A shared key');
  answer(() => errorResponse(429, 'rate_limited'));
  await add(app);
  await screen.findByText('The server was not added');
  await press(app, 'Back');
  await at('signIn');
  return app;
}
async function askedForKey(app: App) {
  await app.user.click(button('Access'));
  await at('access');
  await add(app);
  await at('signIn');
  expect(errorOf('Key')).toMatch(/^Type it/);
}

/** A fact of the summary over the step. */
const said = (name: string) =>
  screen.getAllByRole('term').find((term) => term.textContent === name)?.nextElementSibling
    ?.textContent;

describe('the three steps', () => {
  it('sends nothing before the last button, and then one request for only the person', async () => {
    const app = await mount();
    await fill(app, 'Description', 'Issues');
    await toAccess(app);
    expect(radio('Only me and other administrators, for now')).toHaveProperty(
      'ariaChecked',
      'true',
    );
    expect(screen.getByText('Try it first, then open it on the Access tab.')).toBeTruthy();
    expect(app.sent).toEqual([]);
    await add(app);
    await screen.findByText('YouTrack added');
    await arrived(app);
    expect(app.sent).toEqual([
      {
        slug: 'youtrack',
        name: 'YouTrack',
        description: 'Issues',
        url: ADDRESS,
        auth: { kind: 'none' },
        access: { kind: 'groups', groups: [], users: [ME] },
        timeoutMs: 120_000,
        dailyLimit: null,
        newTools: 'show',
      },
    ]);
    // Nobody is asked about leaving.
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(await screen.findByRole('heading', { level: 1, name: /^YouTrack/ })).toBeTruthy();
  });

  it('a step that is wrong keeps the person, at its first wrong field', async () => {
    const app = await mount();
    await fill(app, 'Address', 'yt.example.com');
    await fill(app, 'Prefix', 'My Server');
    await press(app, 'Continue');
    await waitFor(() => expect(document.activeElement).toBe(field('Address')));
    expect(errorOf('Address')).toBe('Enter a valid http(s) address');
    expect(errorOf('Name')).toBe('Required field');
    expect(errorOf('Prefix')).toBe(
      '2 to 32 lowercase letters, digits and dashes, starting with a letter',
    );
    expect(errorOf('Description')).toBeNull();
    // An error goes with the next change of its field.
    await fill(app, 'Address', ADDRESS);
    expect(errorOf('Address')).toBeNull();
    expect(errorOf('Name')).toBe('Required field');
  });

  it('the sign-in step starts with an own account and checks only itself', async () => {
    const app = await mount();
    await toSignIn(app);
    expect(radio('Their own account')).toHaveProperty('ariaChecked', 'true');
    expect(field('Callback address').value).toBe(
      `${window.location.origin}/api/connections/callback`,
    );
    await press(app, 'Continue');
    await waitFor(() => expect(document.activeElement).toBe(field('Client ID')));
    expect(errorOf('Authorize address')).toBe('Enter a valid http(s) address');
    expect(app.sent).toEqual([]);
  });

  it('each step takes the focus to its heading and says where it is', async () => {
    const app = await mount();
    const steps = within(screen.getByRole('list', { name: 'Steps' }));
    const current = () =>
      steps
        .getAllByRole('listitem')
        .filter((item) => item.getAttribute('aria-current') === 'step')
        .map((item) => item.textContent);
    expect(current()).toEqual(['1Address']);
    expect(steps.queryAllByRole('button')).toEqual([]);
    await toSignIn(app);
    expect(document.activeElement).toBe(await at('signIn'));
    expect(current()).toEqual(['2Sign-in']);
    expect(steps.getAllByRole('button').map((b) => b.textContent)).toEqual(['Address']);
    await app.user.click(steps.getByRole('button', { name: 'Address' }));
    expect(document.activeElement).toBe(await at('address'));
    // The one that was reached stays open, the one that was not does not.
    expect(steps.getAllByRole('button').map((b) => b.textContent)).toEqual(['2Sign-in']);
  });

  it('going back and forth loses nothing', async () => {
    const app = await mount();
    await toAccess(app, 'A shared key');
    await app.user.click(radio('Only some groups and people'));
    await app.user.type(screen.getByRole('combobox', { name: 'Groups' }), 'dev{Enter}');
    await app.user.keyboard('{Escape}');
    await press(app, 'Back');
    await at('signIn');
    expect(field('Key').value).toBe(TYPED);
    await press(app, 'Back');
    await at('address');
    expect(field('Name').value).toBe('YouTrack');
    await press(app, 'Continue');
    await at('signIn');
    await press(app, 'Continue');
    await at('access');
    expect(button('Remove group dev')).toBeTruthy();
    await add(app);
    await arrived(app);
    expect(app.sent[0]).toMatchObject({
      secret: TYPED,
      access: { kind: 'groups', groups: ['dev'] },
    });
  });

  it('the last step shows what the others say', async () => {
    const app = await mount();
    await toSignIn(app);
    expect(said('Sign-in')).toBeUndefined();
    await app.user.click(radio('No sign-in'));
    await press(app, 'Continue');
    await at('access');
    expect(said('Server')).toBe('YouTrack, youtrack');
    expect(said('Address')).toBe(ADDRESS);
    expect(said('Sign-in')).toBe('No sign-in');
  });

  it('a double press of "Continue" does not press the button of the next step', async () => {
    const app = await mount();
    await toSignIn(app);
    await app.user.click(radio('No sign-in'));
    await app.user.dblClick(button('Continue'));
    await at('access');
    await app.user.click(screen.getByRole('switch', { name: /^Hide new tools/ }));
    expect(app.sent).toEqual([]);
  });

  it('what was broken on an earlier step is found at the end', async () => {
    const app = await mount();
    await toAccess(app);
    await app.user.click(button('Address'));
    await fill(app, 'Name', '');
    await app.user.click(button('Access'));
    await add(app);
    await at('address');
    await waitFor(() => expect(document.activeElement).toBe(field('Name')));
    expect(errorOf('Name')).toBe('Required field');
    expect(app.sent).toEqual([]);
  });
});

describe('the prefix', () => {
  it('follows the name, and its example follows it', async () => {
    const app = await mount();
    hint('Starts the name of every tool. It cannot be changed later.');
    await fill(app, 'Name', 'My  Server!');
    expect(field('Prefix').value).toBe('my-server');
    hint('Starts the name of every tool: my-server.get_issue. It cannot be changed later.');
  });

  it('stays as the person wrote it, also empty', async () => {
    const app = await mount();
    await fill(app, 'Name', 'You');
    await fill(app, 'Prefix', 'yt');
    await app.user.type(field('Name'), 'Track');
    expect(field('Prefix').value).toBe('yt');
    await fill(app, 'Prefix', '');
    await app.user.type(field('Name'), ' 2');
    expect(field('Prefix').value).toBe('');
    hint('Starts the name of every tool. It cannot be changed later.');
  });

  it('takes no more than the server does', async () => {
    const app = await mount();
    await fill(app, 'Prefix', 'a'.repeat(40));
    expect(field('Prefix').value).toBe('a'.repeat(32));
  });
});

describe('an error goes with what deals with it', () => {
  it('of the prefix, when the name writes another one', async () => {
    const app = await mount();
    await press(app, 'Continue');
    expect(errorOf('Prefix')).toMatch(/^2 to 32/);
    await app.user.type(field('Name'), 'You');
    expect(errorOf('Prefix')).toBeNull();
    // Not when the name has no say in it.
    await fill(app, 'Prefix', '1');
    await press(app, 'Continue');
    await app.user.type(field('Name'), 'Track');
    expect(errorOf('Prefix')).toMatch(/^2 to 32/);
  });

  it('of the sign-in, with another way', async () => {
    const app = await mount();
    await toSignIn(app);
    await press(app, 'Continue');
    expect(errorOf('Client ID')).toBe('Required field');
    await app.user.click(radio('No sign-in'));
    await app.user.click(radio('Their own account'));
    expect(errorOf('Client ID')).toBeNull();
  });

  it('of the access, with "only me", and of the timeout, with its edit', async () => {
    const app = await mount();
    await toAccess(app);
    await app.user.click(radio('Only some groups and people'));
    await press(app, 'Limits');
    const timeout = 'Stop waiting for a call after, seconds';
    await fill(app, timeout, '0');
    await add(app);
    expect(errorOf(timeout)).toMatch(/^From 1 to 600 seconds/);
    expect(screen.getByText('List at least one group or person')).toBeTruthy();
    await app.user.type(field(timeout), '5');
    expect(errorOf(timeout)).toBeNull();
    expect(screen.getByText('List at least one group or person')).toBeTruthy();
    await app.user.click(radio('Only me and other administrators, for now'));
    await app.user.click(radio('Only some groups and people'));
    expect(screen.queryByText('List at least one group or person')).toBeNull();
  });
});

describe('what is sent', () => {
  it('an OAuth server with scopes, parameters and the client secret', async () => {
    const app = await mount();
    await toSignIn(app);
    await fill(app, 'Authorize address', 'https://hub.example.com/authorize');
    await fill(app, 'Token address', 'https://hub.example.com/token');
    expect(screen.queryByText(/^Go on without one/)).toBeNull();
    await fill(app, 'Client ID', 'cid');
    expect(screen.getByText(/^Go on without one/)).toBeTruthy();
    await fill(app, 'Client secret', TYPED);
    expect(screen.queryByText(/^Go on without one/)).toBeNull();
    await fill(app, 'Scopes', 'YouTrack Hub');
    await press(app, 'More OAuth settings');
    await press(app, 'Add a parameter');
    await fill(app, 'Name 1', 'access_type');
    await fill(app, 'Value 1', 'offline');
    await press(app, 'Continue');
    await at('access');
    await add(app);
    await arrived(app);
    expect(app.sent[0]?.secret === TYPED).toBe(true);
    expect(app.sent[0]?.auth).toEqual({
      kind: 'oauth_user',
      header: 'Authorization',
      template: 'Bearer {secret}',
      oauth: {
        authorizeUrl: 'https://hub.example.com/authorize',
        tokenUrl: 'https://hub.example.com/token',
        clientId: 'cid',
        scopes: ['YouTrack', 'Hub'],
        extraAuthorizeParams: { access_type: 'offline' },
      },
    });
  });

  it('what becomes of new tools, and the limits', async () => {
    const app = await mount();
    await toAccess(app);
    expect(
      screen.getByText('The first ones too: agents see nothing until you show the tools.'),
    ).toBeTruthy();
    await app.user.click(screen.getByRole('switch', { name: 'Hide new tools until I check them' }));
    await press(app, 'Limits');
    await fill(app, 'Calls a day for each person', '50');
    await fill(app, 'Stop waiting for a call after, seconds', '1.5');
    await add(app);
    await arrived(app);
    expect(app.sent[0]).toMatchObject({ newTools: 'hide', dailyLimit: 50, timeoutMs: 1500 });
  });
});

it('each refusal opens the part its field is folded in', async () => {
  const app = await mount();
  await toSignIn(app);
  await app.user.click(radio('A shared key'));
  await app.user.click(button('How the key is sent'));
  await fill(app, 'Header', '');
  await app.user.click(button('How the key is sent'));
  expect(screen.queryByLabelText('Header')).toBeNull();
  await press(app, 'Continue');
  await waitFor(() => expect(document.activeElement).toBe(field('Header')));
  expect(errorOf('Header')).toBe('Required field');
});

describe('who can use it', () => {
  it('everyone', async () => {
    const app = await mount();
    await toAccess(app);
    await app.user.click(radio('Everyone who can sign in'));
    await add(app);
    expect(await sentAccess(app)).toEqual({ kind: 'all' });
  });

  it('only groups: no users key', async () => {
    const app = await some();
    await app.user.click(groups());
    await app.user.click(await screen.findByRole('option', { name: 'local:ops' }));
    await app.user.keyboard('{Escape}');
    await add(app);
    expect(await sentAccess(app)).toEqual({ kind: 'groups', groups: ['local:ops'] });
  });

  it('only people, and not the one who adds it', async () => {
    const app = await some();
    await app.user.type(people(), 'An');
    await app.user.click(await screen.findByRole('option', { name: /Anna/ }));
    await add(app);
    expect(await sentAccess(app)).toEqual({ kind: 'groups', groups: [], users: [ANNA] });
  });

  it('a group typed freely, also one still in the input; nobody is known in it', async () => {
    const app = await some();
    const input = groups();
    // Typed and deleted again: not a group.
    await app.user.type(input, 'x{Backspace}');
    await app.user.type(input, 'Platform Team{Enter}');
    expect(button('Remove group Platform Team')).toBeTruthy();
    expect(
      await screen.findByText(/knows nobody in “Platform Team” whose account is turned on/),
    ).toBeTruthy();
    // The open list hides the rest of the page from the accessibility tree; a click still lands.
    await app.user.type(input, 'release');
    await app.user.click(screen.getByRole('button', { name: 'Add the server', hidden: true }));
    expect(await sentAccess(app)).toEqual({
      kind: 'groups',
      groups: ['Platform Team', 'release'],
    });
  });

  it.each(['Groups', 'People'])('Escape in %s takes nobody out', async (name) => {
    const { user } = await some();
    await user.type(groups(), 'dev{Enter}');
    await user.keyboard('{Escape}');
    await user.type(people(), 'An');
    await user.click(await screen.findByRole('option', { name: /Anna/ }));
    await user.keyboard('{Escape}');
    act(() => screen.getByRole('combobox', { name }).focus());
    await user.keyboard('{Escape}{Escape}');
    expect(button('Remove group dev')).toBeTruthy();
    expect(button('Remove Anna')).toBeTruthy();
  });

  it.each(['Groups', 'People'])('Enter in %s never adds the server', async (name) => {
    const app = await some();
    await app.user.type(groups(), 'dev{Enter}');
    await app.user.keyboard('{Escape}');
    // Not by a click: the list stays closed, and Enter picks nothing from it.
    act(() => screen.getByRole('combobox', { name }).focus());
    await app.user.keyboard('{Enter}{Enter}');
    expect(button('Add the server')).toBeTruthy();
    expect(app.sent).toEqual([]);
    expect(button('Remove group dev')).toBeTruthy();
  });

  it('neither groups nor people is refused before sending', async () => {
    const app = await some();
    await add(app);
    expect(await screen.findByText('List at least one group or person')).toBeTruthy();
    expect(app.sent).toEqual([]);
  });

  it('a person the server does not know is told under People', async () => {
    const app = await some();
    answer(() => errorResponse(422, 'invalid_access', `unknown user ${ANNA}`));
    await app.user.type(groups(), 'dev{Enter}');
    await app.user.keyboard('{Escape}');
    await add(app);
    await waitFor(() => expect(errorOf('People')).toBe(`unknown user ${ANNA}`));
    expect(document.activeElement).toBe(people());
  });

  it('the same about "only me" is told over the button: there is no field', async () => {
    const app = await mount();
    await toAccess(app);
    answer(() => errorResponse(422, 'invalid_access', `unknown user ${ME}`));
    await add(app);
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('The server was not added');
    expect(alert.textContent).toContain(`unknown user ${ME}`);
  });
});

describe('a refusal', () => {
  it('of the prefix brings the person back to it, and only the key is typed again', async () => {
    const app = await mount();
    await toAccess(app, 'A shared key');
    await app.user.click(radio('Everyone who can sign in'));
    answer(() => errorResponse(409, 'server_exists', 'server "youtrack" already exists'));
    await add(app);
    await at('address');
    await waitFor(() => expect(document.activeElement).toBe(field('Prefix')));
    expect(errorOf('Prefix')).toBe('Another server has this prefix');
    expect(
      screen.getByText(/^What you entered is still here, but not the key\. Enter it again/),
    ).toBeTruthy();
    await waitFor(() => expect(cached(app.queryClient).includes(TYPED)).toBe(false));

    await fill(app, 'Prefix', 'yt');
    expect(errorOf('Prefix')).toBeNull();
    await app.user.click(button('Access'));
    expect(radio('Everyone who can sign in')).toHaveProperty('ariaChecked', 'true');
    // It does not go without the key that was meant to be there.
    await add(app);
    await at('signIn');
    await waitFor(() => expect(document.activeElement).toBe(field('Key')));
    expect(field('Key').value === '').toBe(true);
    expect(errorOf('Key')).toMatch(/^Type it/);
    expect(screen.getByText('The key you typed is not kept after an attempt. Enter it again.'));
  });

  it('a key that is gone may be left out, once the person goes on from its field', async () => {
    const app = await mount();
    await toAccess(app, 'A shared key');
    const bodies: CreateServerRequest[] = [];
    server.use(
      http.post('/api/servers', async ({ request }) => {
        bodies.push(CreateServerRequest.parse(await request.json()));
        return bodies.length === 1
          ? errorResponse(503, 'internal')
          : HttpResponse.json(serverView({ slug: 'youtrack' }), { status: 201 });
      }),
    );
    await add(app);
    await screen.findByText('The server was not added');
    await add(app);
    await at('signIn');
    await press(app, 'Continue');
    await at('access');
    await add(app);
    await arrived(app);
    expect(bodies.map((body) => 'secret' in body)).toEqual([true, false]);
  });

  describe('the key that is gone is asked for', () => {
    it('also when a character was typed and deleted', async () => {
      const app = await afterKeyFailed();
      await app.user.type(field('Key'), 'x{Backspace}');
      await askedForKey(app);
    });

    it('also after a look at another way to sign in, which needs none', async () => {
      const app = await afterKeyFailed();
      await app.user.click(radio('No sign-in'));
      expect(screen.queryByText(/not kept after an attempt/)).toBeNull();
      await app.user.click(radio('A shared key'));
      expect(screen.getByText(/^The key you typed is not kept/)).toBeTruthy();
      await askedForKey(app);
    });
  });

  it('shows the hidden characters of what the gateway says', async () => {
    const app = await mount();
    await toAccess(app, 'Their own token');
    answer(
      () => errorResponse(422, 'invalid_request', 'not \u202Ethis'),
      () => errorResponse(422, 'invalid_auth', 'header name \u202EHost is reserved'),
    );
    await add(app);
    expect((await screen.findByRole('alert')).textContent).toContain('not U+202Ethis');
    await add(app);
    await at('signIn');
    expect(errorOf('Header')).toBe('header name U+202EHost is reserved');
  });

  it('does not say that everything is still here when the key is not', async () => {
    const app = await mount();
    await toAccess(app, 'A shared key');
    answer(() => errorResponse(429, 'rate_limited'));
    await add(app);
    expect((await screen.findByRole('alert')).textContent).not.toContain('still here');
    expect(screen.getByText(/^What you entered is still here, but not the key/)).toBeTruthy();
  });

  it('that comes during the question about leaving has the focus after it', async () => {
    const app = await mount();
    await toAccess(app);
    const { release } = await held(app);
    await app.user.click(within(screen.getByRole('main')).getByRole('link', { name: 'Servers' }));
    const question = await screen.findByRole('alertdialog');
    release(errorResponse(409, 'server_exists', 'server exists'));
    await waitFor(() => expect(errorOf('Prefix')).toBe('Another server has this prefix'));
    await app.user.click(within(question).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(field('Prefix')));
  });

  it('of the scope openid is told under Scopes', async () => {
    const app = await mount();
    await toSignIn(app);
    await fill(app, 'Authorize address', 'https://hub.example.com/authorize');
    await fill(app, 'Token address', 'https://hub.example.com/token');
    await fill(app, 'Client ID', 'cid');
    await fill(app, 'Scopes', 'openid');
    await press(app, 'Continue');
    await at('access');
    answer(() =>
      errorResponse(422, 'invalid_auth', 'the openid scope is not supported for upstream OAuth'),
    );
    await add(app);
    await at('signIn');
    expect(errorOf('Scopes')).toContain('openid');
    await waitFor(() => expect(document.activeElement).toBe(field('Scopes')));
  });

  it('of a header opens the part it is folded in', async () => {
    const app = await mount();
    await toAccess(app, 'Their own token');
    answer(() => errorResponse(422, 'invalid_auth', 'header name Host is reserved'));
    await add(app);
    await at('signIn');
    expect(errorOf('Header')).toBe('header name Host is reserved');
    await waitFor(() => expect(document.activeElement).toBe(field('Header')));
  });

  it('of nothing in particular is told over the button', async () => {
    const app = await mount();
    await toAccess(app);
    answer(() => errorResponse(422, 'invalid_request', 'the body is too large'));
    await add(app);
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('the body is too large');
    expect(alert.textContent).toContain('What you entered is still here.');
  });
});

describe('an answer that is lost', () => {
  it('with the server there: a link to it, and no claim whose it is', async () => {
    const app = await mount();
    await toAccess(app);
    answer(() => {
      app.there.set('youtrack', serverView({ slug: 'youtrack', name: 'YouTrack' }));
      return lost();
    });
    await add(app);
    expect(await told()).toContain('The gateway did not confirm that it added the server');
    expect(await told()).toContain('It may be the one you were adding, or somebody else’s.');
    const link = screen.getByRole('link', { name: 'Open youtrack' });
    expect(link.getAttribute('href')).toBe('/admin/servers/youtrack');
    expect(where(app)).toBe('/admin/servers/new');
  });

  it('with a server the list had before: the prefix is taken', async () => {
    const app = await mount();
    await toAccess(app);
    const other = serverView({ slug: 'youtrack', name: 'Other' });
    app.there.set('youtrack', other);
    app.queryClient.setQueryData(queryKeys.servers, [other]);
    answer(lost);
    await add(app);
    await at('address');
    expect(errorOf('Prefix')).toBe('Another server has this prefix');
  });

  it('with no such server: to try once more', async () => {
    const app = await mount();
    await toAccess(app);
    answer(() => new HttpResponse('Timeout', { status: 504 }));
    await add(app);
    expect(await told()).toContain('There was no server with the prefix “youtrack”');
  });

  it.each([
    ['the list knows it by then', true],
    ['only the server knows it', false],
  ])('a prefix that is taken at the next try may be by this very server: %s', async (_, listed) => {
    const app = await mount();
    await toAccess(app);
    answer(lost, () => {
      app.there.set('youtrack', serverView({ slug: 'youtrack' }));
      return listed ? lost() : errorResponse(409, 'server_exists', 'server exists');
    });
    await add(app);
    expect(await told()).toContain('There was no server with the prefix “youtrack”');
    if (listed) {
      app.queryClient.setQueryData(queryKeys.servers, [serverView({ slug: 'youtrack' })]);
    }
    await add(app);
    expect(await screen.findByRole('link', { name: 'Open youtrack' })).toBeTruthy();
    expect(await told()).toContain('It may be the one you were adding');
    expect(screen.queryByText('Another server has this prefix')).toBeNull();
  });

  it('the secret is gone before anybody knows what became of the server', async () => {
    const app = await mount();
    await toAccess(app, 'A shared key');
    answer(lost);
    let looked = false;
    server.use(
      http.get('/api/servers/youtrack', () => {
        looked = true;
        return new Promise<Response>(() => {});
      }),
    );
    await add(app);
    await waitFor(() => expect(looked).toBe(true));
    await waitFor(() => expect(cached(app.queryClient).includes(TYPED)).toBe(false));
  });

  it('a 404 that is not of the gateway is no word about it', async () => {
    const app = await mount();
    await toAccess(app);
    answer(() => new HttpResponse('Bad gateway', { status: 502 }));
    server.use(
      http.get('/api/servers/youtrack', () => new HttpResponse('No backend', { status: 404 })),
    );
    await add(app);
    expect(await told()).toContain('It may or may not be added');
  });

  it('what is told of an attempt goes when another prefix is typed', async () => {
    const app = await mount();
    await toAccess(app);
    answer(() => {
      app.there.set('youtrack', serverView({ slug: 'youtrack' }));
      return lost();
    });
    await add(app);
    await screen.findByRole('link', { name: 'Open youtrack' });
    await app.user.click(button('Address'));
    await app.user.type(field('Description'), 'x');
    await app.user.click(button('Access'));
    expect(screen.getByRole('link', { name: 'Open youtrack' })).toBeTruthy();
    await app.user.click(button('Address'));
    await app.user.type(field('Prefix'), '2');
    await app.user.click(button('Access'));
    expect(screen.queryByRole('link', { name: 'Open youtrack' })).toBeNull();
    expect(screen.queryByText('The gateway did not confirm that it added the server')).toBeNull();
  });

  it('with no word about it: it may or may not be there', async () => {
    const app = await mount();
    await toAccess(app);
    answer(lost);
    server.use(http.get('/api/servers/youtrack', lost));
    await add(app);
    expect(await told()).toContain('It may or may not be added');
  });
});

describe('while the server is added', () => {
  it('says so, takes no second press and keeps the steps', async () => {
    const app = await mount();
    await toAccess(app);
    const { asked, release } = await held(app);
    const busy = button('Adding and loading tools…');
    expect(isOff(busy)).toBe(true);
    expect(document.activeElement).toBe(busy);
    expect(screen.getByText('This can take a minute.').getAttribute('role')).toBe('status');
    expect(isOff(button('Back'))).toBe(true);
    expect(isOff(button('Address'))).toBe(true);
    expect(screen.getByRole('region', { name: TITLES.access }).hasAttribute('inert')).toBe(true);
    await app.user.click(busy);
    await app.user.click(button('Back'));
    await at('access');
    release(added());
    await arrived(app);
    expect(asked).toEqual(['add']);
  });

  it('sent with Enter from a field, the button takes the focus of the field', async () => {
    const app = await mount();
    await toAccess(app);
    await press(app, 'Limits');
    answer(() => new Promise<Response>(() => {}));
    await app.user.type(field('Calls a day for each person'), '5{Enter}');
    await waitFor(() => expect(document.activeElement).toBe(button('Adding and loading tools…')));
  });

  it('a page that is left is not taken elsewhere, and the secret is in no cache', async () => {
    const app = await mount();
    await toAccess(app, 'A shared key');
    const { release } = await held(app);
    expect(cached(app.queryClient).includes(TYPED)).toBe(true);
    await app.user.click(within(screen.getByRole('main')).getByRole('link', { name: 'Servers' }));
    const question = await screen.findByRole('alertdialog', {
      name: 'Leave while the server is being added?',
    });
    await app.user.click(within(question).getByRole('button', { name: 'Leave' }));
    await waitFor(() => expect(where(app)).not.toBe('/admin/servers/new'));
    const other = where(app);
    release(added());
    expect(await screen.findByText('YouTrack added')).toBeTruthy();
    await waitFor(() => expect(cached(app.queryClient).includes(TYPED)).toBe(false));
    expect(where(app)).toBe(other);
  });

  it('nor when the answer comes just as the person leaves', async () => {
    const app = await mount();
    await toAccess(app);
    const { release } = await held(app);
    await app.user.click(within(screen.getByRole('main')).getByRole('link', { name: 'Servers' }));
    const question = await screen.findByRole('alertdialog');
    const paths = new Set<string>();
    app.router.subscribe(({ location }) => paths.add(location.pathname));
    // The press and the answer before the page has gone.
    act(() => within(question).getByRole('button', { name: 'Leave' }).click());
    release(added());
    expect(await screen.findByText('YouTrack added')).toBeTruthy();
    await waitFor(() => expect(where(app)).toBe('/admin/servers'));
    expect(paths).not.toContain('/admin/servers/youtrack');
  });
});

it('a first update that failed is told on the page of the server', async () => {
  const app = await mount({
    view: { lastSyncAt: '2026-12-24T10:00:00Z', lastSyncError: 'connection refused' },
  });
  await toAccess(app);
  await add(app);
  await arrived(app);
  expect(await screen.findByText('YouTrack added')).toBeTruthy();
  expect(await screen.findByText('The tools could not be updated')).toBeTruthy();
});

it('a new server makes the servers and their failures out of date', async () => {
  const app = await mount();
  const keys = [queryKeys.servers, queryKeys.failingServers, queryKeys.connections];
  await toAccess(app);
  for (const key of keys) app.queryClient.setQueryData(key, []);
  // The menu reads its connections again, and nobody waits for them.
  let asked = 0;
  server.use(
    http.get('/api/connections', () => {
      asked += 1;
      return new Promise<Response>(() => {});
    }),
  );
  await add(app);
  await arrived(app);
  await waitFor(() => expect(asked).toBe(1));
  const old = [queryKeys.servers, queryKeys.failingServers];
  expect(old.map((key) => app.queryClient.getQueryState(key)?.isInvalidated)).toEqual([true, true]);
});

it('asks before what was typed is left', async () => {
  const app = await mount();
  await fill(app, 'Name', 'YouTrack');
  await app.user.click(screen.getByRole('link', { name: 'Cancel' }));
  const question = await screen.findByRole('alertdialog');
  await app.user.click(within(question).getByRole('button', { name: 'Leave' }));
  await waitFor(() => expect(where(app)).toBe('/admin/servers'));
});

it('a page with nothing in it is left without a question', async () => {
  const app = await mount();
  await app.user.type(field('Prefix'), 'a{Backspace}');
  await app.user.click(screen.getByRole('link', { name: 'Cancel' }));
  await waitFor(() => expect(where(app)).toBe('/admin/servers'));
});
