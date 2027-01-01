import { CreateTokenRequest, type TokenSummary } from '@mcp/contracts';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { useRef, useState } from 'react';
import { describe, expect, it } from 'vite-plus/test';
import { useTokens } from '@/api/queries.ts';
import { AuthProvider, useAuth } from '@/auth/AuthProvider.tsx';
import { AGENT_NAMES } from '../../test/agents.ts';
import { cached } from '../../test/cached.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { wholeText } from '../../test/wholeText.ts';
import { ConnectAgentDialog } from './ConnectAgentDialog.tsx';

const TOKEN = 'sk_abcdSECRETSECRET';
const ADDRESS = 'https://tools.example.com/gateway/mcp';
const COMMAND = `claude mcp add --transport http mcp-registry ${ADDRESS}`;
const HEADER = `Authorization: Bearer ${TOKEN}`;
const USE_TOKEN = 'My agent has no browser, use a token';
const USE_BROWSER = 'Sign in through the browser instead';

/** A page with the button that opens the dialog and the person's tokens. */
function Page({
  browser,
  opener = 'stays',
}: {
  browser: boolean | undefined;
  opener?: 'stays' | 'goes';
}) {
  const [open, setOpen] = useState(false);
  const { me } = useAuth();
  const [learned, setLearned] = useState(browser);
  const [left, setLeft] = useState(false);
  const main = useRef<HTMLElement>(null);
  const tokens = useTokens();
  return (
    <main ref={main} tabIndex={-1}>
      {me && <p>{me.name}</p>}
      {!(open && opener === 'goes') && (
        <button type="button" onClick={() => setOpen(true)}>
          Open
        </button>
      )}
      <ul>
        {tokens.data?.map(({ id, name }) => (
          <li key={id}>{name}</li>
        ))}
      </ul>
      {/* What the server allows becomes known while the dialog is open. */}
      <button type="button" onClick={() => setLearned((now) => (now === undefined ? false : !now))}>
        The answer about browser sign-in
      </button>
      <button type="button" onClick={() => setLeft(true)}>
        Leave
      </button>
      {!left && (
        <ConnectAgentDialog
          open={open}
          onClose={() => setOpen(false)}
          browser={learned}
          fallbackFocus={main}
        />
      )}
    </main>
  );
}

async function openDialog({
  browser = true,
  known = true,
  opener,
}: { browser?: boolean; known?: boolean; opener?: 'stays' | 'goes' } = {}) {
  let tokens: TokenSummary[] = [];
  const posted: unknown[] = [];
  let gate = Promise.resolve();
  server.use(
    http.get('/api/tokens', () => HttpResponse.json(tokens)),
    http.post('/api/tokens', async ({ request }) => {
      const body = CreateTokenRequest.parse(await request.json());
      posted.push(body);
      await gate;
      const made = { id: 't1', prefix: 'sk_abcd', expiresAt: '2027-01-28T10:00:00.000Z' };
      tokens = [
        {
          ...made,
          name: body.name,
          createdAt: '2026-10-30T10:00:00Z',
          lastUsedAt: null,
          revokedAt: null,
        },
      ];
      return HttpResponse.json({ ...made, token: TOKEN }, { status: 201 });
    }),
  );
  signIn('member', 'u1', ADDRESS);
  const app = renderWithApp(
    <AuthProvider>
      <Page browser={known ? browser : undefined} {...(opener && { opener })} />
    </AuthProvider>,
  );
  await screen.findByText('Anna');
  await app.user.click(screen.getByRole('button', { name: 'Open' }));
  await screen.findByRole('dialog', { name: 'Connect an agent' });
  return {
    ...app,
    posted,
    /** The server answers with a new token only after the returned function is called. */
    hold: () => {
      let release!: () => void;
      gate = new Promise((resolve) => (release = resolve));
      return release;
    },
  };
}

type User = Awaited<ReturnType<typeof openDialog>>['user'];

const dialog = () => within(screen.getByRole('dialog'));
const value = (label: string) => dialog().getByLabelText<HTMLInputElement>(label).value;
const press = (user: User, name: string) => user.click(dialog().getByRole('button', { name }));
const agents = () => within(dialog().getByRole('radiogroup', { name: 'Agent' }));
const choose = (user: User, name: string) => user.click(agents().getByRole('radio', { name }));
/** What the page learns while the dialog is open. The button is behind it, so not for a pointer. */
const learn = () => act(() => screen.getByText('The answer about browser sign-in').click());
const describes = (field: HTMLElement) => field.getAttribute('aria-describedby')?.split(' ');
const pressOutside = (user: User) =>
  user.click(document.querySelector('[data-slot="dialog-overlay"]')!);
/** A dialog that closes is on the page a moment longer. */
const expectOpen = () => expect(screen.getByRole('dialog').dataset).toHaveProperty('open');
const closed = () => waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

async function createToken(user: User) {
  await user.type(dialog().getByLabelText('Name'), 'laptop');
  await press(user, 'Create');
  await dialog().findByText('The token is shown only once');
}

it('offers the agents with a command first', async () => {
  await openDialog();
  expect(
    agents()
      .getAllByRole('radio')
      .map((radio) => radio.textContent),
  ).toEqual(AGENT_NAMES);
});

it('a late "no" of the server takes the command away, but not the focus', async () => {
  await openDialog({ browser: false, known: false });
  act(() => dialog().getByRole('button', { name: 'Copy: Connect command' }).focus());
  learn();
  expect(await dialog().findByLabelText('Name')).toBeTruthy();
  expect(document.activeElement).toBe(dialog().getByRole('group', { name: 'How to connect' }));
});

describe('signing in through the browser', () => {
  it('Claude Code gets a command and the way to its sign-in', async () => {
    const { user } = await openDialog();
    expect(dialog().getByRole('radio', { name: 'Claude Code' })).toHaveProperty(
      'ariaChecked',
      'true',
    );
    expect(value('Connect command')).toBe(COMMAND);
    expect(dialog().getByText(wholeText(/type \/mcp in Claude Code/))).toBeTruthy();
    await press(user, 'Copy: Connect command');
    expect(await navigator.clipboard.readText()).toBe(COMMAND);
  });

  it('Codex gets a command of its own', async () => {
    const { user } = await openDialog();
    await choose(user, 'Codex');
    const command = `codex mcp add mcp-registry --url ${ADDRESS}`;
    expect(value('Connect command')).toBe(command);
    expect(dialog().getByText(wholeText(/codex mcp login mcp-registry/))).toBeTruthy();
    await press(user, 'Copy: Connect command');
    expect(await navigator.clipboard.readText()).toBe(command);
  });

  it('OpenCode gets a command, and one more for the sign-in', async () => {
    const { user } = await openDialog();
    await choose(user, 'OpenCode');
    expect(value('Connect command')).toBe(`opencode mcp add mcp-registry --url ${ADDRESS}`);
    expect(value('Sign-in command')).toBe('opencode mcp auth mcp-registry');
    await press(user, 'Copy: Sign-in command');
    expect(await navigator.clipboard.readText()).toBe('opencode mcp auth mcp-registry');
  });

  it.each([
    ['Cursor', 'Cursor'],
    ['Another agent', 'your agent'],
  ])('%s gets the address, where it goes and what else to do', async (agent, name) => {
    const { user } = await openDialog();
    await choose(user, agent);
    expect(value('Address')).toBe(ADDRESS);
    expect(
      dialog().getByText(
        wholeText(
          `Add an MCP server with this address in the settings of ${name}. If it supports sign-in to MCP servers, it opens your browser. If not, use a token.`,
        ),
      ),
    ).toBeTruthy();
    expect(dialog().queryByLabelText('Connect command')).toBeNull();
    expect(dialog().queryByLabelText('Header')).toBeNull();
    await press(user, 'Copy: Address');
    expect(await navigator.clipboard.readText()).toBe(ADDRESS);
  });

  it('changes to a token and back, with the focus on the same button', async () => {
    const { user } = await openDialog();
    await press(user, USE_TOKEN);
    expect(dialog().getByLabelText('Name')).toBeTruthy();
    expect(dialog().queryByLabelText('Connect command')).toBeNull();
    const back = dialog().getByRole('button', { name: USE_BROWSER });
    expect(document.activeElement).toBe(back);
    await user.click(back);
    expect(value('Connect command')).toBe(COMMAND);
    expect(dialog().queryByLabelText('Name')).toBeNull();
    expect(document.activeElement).toBe(dialog().getByRole('button', { name: USE_TOKEN }));
  });

  it('that turns out to be off stays the way of this opening: a half-typed form is kept', async () => {
    const { user } = await openDialog();
    await press(user, USE_TOKEN);
    await user.type(dialog().getByLabelText('Name'), 'lap');
    learn();
    expect(value('Name')).toBe('lap');
    await press(user, USE_BROWSER);
    expect(value('Connect command')).toBe(COMMAND);

    await press(user, 'Close');
    await closed();
    await user.click(screen.getByRole('button', { name: 'Open' }));
    await screen.findByRole('dialog');
    expect(dialog().getByLabelText('Name')).toBeTruthy();
    expect(dialog().queryByRole('button', { name: USE_BROWSER })).toBeNull();
  });
});

describe('opened before it is known whether browser sign-in is on', () => {
  it('shows the token form once it turns out to be off, and stays with that', async () => {
    const { user } = await openDialog({ known: false });
    expect(value('Connect command')).toBe(COMMAND);
    dialog().getByRole('button', { name: USE_TOKEN }).focus();
    learn(); // off
    expect(dialog().getByLabelText('Name')).toBeTruthy();
    expect(dialog().queryByLabelText('Connect command')).toBeNull();
    expect(dialog().queryByRole('button', { name: USE_TOKEN })).toBeNull();
    expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true);

    await user.type(dialog().getByLabelText('Name'), 'lap');
    learn(); // on
    expect(value('Name')).toBe('lap');
    expect(dialog().queryByRole('button', { name: USE_BROWSER })).toBeNull();
  });

  it('keeps what is typed in the token form and the chosen agent', async () => {
    const { user } = await openDialog({ known: false });
    await choose(user, 'Codex');
    await press(user, USE_TOKEN);
    await user.type(dialog().getByLabelText('Name'), 'lap');
    learn(); // off
    expect(value('Name')).toBe('lap');
    expect(document.activeElement).toBe(dialog().getByLabelText('Name'));
    expect(dialog().queryByRole('button', { name: USE_BROWSER })).toBeNull();
    expect(agents().getByRole('radio', { name: 'Codex' })).toHaveProperty('ariaChecked', 'true');
  });
});

describe('with a token', () => {
  it('is the only way when browser sign-in is off', async () => {
    await openDialog({ browser: false });
    expect(
      dialog().getByText('The agent signs in with a token. Create one for it here.'),
    ).toBeTruthy();
    expect(dialog().getByLabelText('Name')).toBeTruthy();
    expect(dialog().queryByRole('button', { name: USE_TOKEN })).toBeNull();
    expect(dialog().queryByRole('button', { name: USE_BROWSER })).toBeNull();
  });

  it('stays the only way of this opening, with what is typed, when the other one turns out to be on', async () => {
    const { user } = await openDialog({ browser: false });
    await user.type(dialog().getByLabelText('Name'), 'lap');
    learn();
    expect(value('Name')).toBe('lap');
    expect(dialog().queryByRole('button', { name: USE_BROWSER })).toBeNull();
  });

  it('asks for a name and a whole number of days before it sends anything', async () => {
    const { user, posted } = await openDialog({ browser: false });
    await press(user, 'Create');
    expect(describes(dialog().getByLabelText('Name'))).toContain(
      dialog().getByText('Enter a name').id,
    );
    await user.type(dialog().getByLabelText('Name'), ' laptop ');
    const days = dialog().getByLabelText('Works for, days');
    await user.type(days, '1.5');
    await press(user, 'Create');
    expect(describes(days)).toContain(
      dialog().getByText('Enter a whole number of days, 1 or more').id,
    );
    expect(posted).toEqual([]);
    await user.clear(days);
    await user.type(days, '30');
    await press(user, 'Create');
    await dialog().findByText('The token is shown only once');
    expect(posted).toEqual([{ name: 'laptop', days: 30 }]);
  });

  it('shows the refusal of the days under their field', async () => {
    const { user } = await openDialog({ browser: false });
    server.use(
      http.post('/api/tokens', () =>
        errorResponse(422, 'invalid_request', 'days: must be from 1 to 90'),
      ),
    );
    await user.type(dialog().getByLabelText('Name'), 'laptop');
    await user.type(dialog().getByLabelText('Works for, days'), '500');
    await press(user, 'Create');
    const refusal = await dialog().findByText('Must be from 1 to 90');
    expect(describes(dialog().getByLabelText('Works for, days'))).toContain(refusal.id);
  });

  it.each([
    ['Cursor', /settings of Cursor/],
    ['Another agent', /settings of your agent/],
  ])('choosing %s keeps the token that is shown, and so does going back', async (agent, where) => {
    const { user, posted } = await openDialog({ browser: false });
    await createToken(user);
    expect(dialog().getByText(/Copy it now/)).toBeTruthy();
    expect(value('Connect command')).toBe(`${COMMAND} --header "${HEADER}"`);
    await choose(user, agent);
    expect(value('Address')).toBe(ADDRESS);
    expect(value('Header')).toBe(HEADER);
    expect(dialog().getByText(where).textContent).toContain('this address and this header');
    expect(dialog().queryByLabelText('Connect command')).toBeNull();
    await press(user, 'Copy: Header');
    expect(await navigator.clipboard.readText()).toBe(HEADER);
    await choose(user, 'Claude Code');
    expect(value('Connect command')).toBe(`${COMMAND} --header "${HEADER}"`);
    expect(posted).toHaveLength(1);
  });

  it('Codex gets it in a variable, and a command that names only the variable', async () => {
    const { user } = await openDialog({ browser: false });
    await createToken(user);
    await choose(user, 'Codex');
    expect(value('Command that sets the token')).toBe(`export MCP_REGISTRY_TOKEN=${TOKEN}`);
    expect(value('Connect command')).toBe(
      `codex mcp add mcp-registry --url ${ADDRESS} --bearer-token-env-var MCP_REGISTRY_TOKEN`,
    );
    expect(dialog().getByText(/reads the variable at every start/)).toBeTruthy();
  });

  it('takes the focus when it takes the place of the form', async () => {
    const { user } = await openDialog();
    await press(user, USE_TOKEN);
    await createToken(user);
    expect(document.activeElement).toBe(dialog().getByRole('group', { name: 'How to connect' }));
    // The other way would drop a token that is shown only once.
    expect(dialog().queryByRole('button', { name: USE_BROWSER })).toBeNull();
  });

  it('the dialog stays while the token is being created', async () => {
    const { user, hold } = await openDialog();
    const release = hold();
    await press(user, USE_TOKEN);
    await user.type(dialog().getByLabelText('Name'), 'laptop');
    await press(user, 'Create');
    await dialog().findByRole('button', { name: 'Creating…' });
    await user.keyboard('{Escape}');
    expect(dialog().getByRole('button', { name: 'Cancel' })).toHaveProperty('disabled', true);
    expect(dialog().getByRole('button', { name: USE_BROWSER })).toHaveProperty('disabled', true);
    release();
    // Still the same opening: it shows the token.
    await dialog().findByText('The token is shown only once');
    expect(value('Connect command')).toContain(TOKEN);
  });

  it('refreshes the list of tokens, and is in no cache while shown or after closing', async () => {
    const { user, queryClient, router } = await openDialog();
    await press(user, USE_TOKEN);
    await createToken(user);
    expect(await screen.findByText('laptop')).toBeTruthy();
    expect(cached(queryClient)).toContain('laptop'); // not vacuous: the caches are read
    expect(cached(queryClient)).not.toContain('SECRETSECRET');

    await press(user, 'Done');
    await closed();
    await waitFor(() => expect(queryClient.getMutationCache().getAll()).toEqual([]));
    expect(cached(queryClient)).not.toContain('SECRETSECRET');
    expect(document.body.innerHTML).not.toContain('SECRETSECRET');
    const stored = [localStorage, sessionStorage].map((storage) => Object.entries(storage));
    expect(JSON.stringify(stored)).not.toContain('SECRETSECRET');
    expect(JSON.stringify(router.state.location)).not.toContain('SECRETSECRET');
  });

  it.each([
    ['refused', () => errorResponse(500, 'internal', 'Try later'), 'Try later'],
    // It holds the token, and the error must not quote it.
    [
      'answered wrongly',
      () => HttpResponse.json({ id: 't1', token: TOKEN }, { status: 201 }),
      'bad_response',
    ],
  ])('is in no cache after a request that is %s', async (_how, answer, told) => {
    const { user, queryClient } = await openDialog({ browser: false });
    server.use(http.post('/api/tokens', answer));
    await user.type(dialog().getByLabelText('Name'), 'laptop');
    await press(user, 'Create');
    await dialog().findByRole('alert');
    expect(cached(queryClient)).toContain(told); // not vacuous: the failure is there
    expect(cached(queryClient)).not.toContain('SECRETSECRET');
    expect(document.body.innerHTML).not.toContain('SECRETSECRET');

    await press(user, 'Cancel');
    await closed();
    await waitFor(() => expect(queryClient.getMutationCache().getAll()).toEqual([]));
    expect(cached(queryClient)).not.toContain('SECRETSECRET');
  });

  it('is in no cache when the dialog is gone before the answer', async () => {
    const { user, queryClient, posted, hold } = await openDialog({ browser: false });
    const release = hold();
    await user.type(dialog().getByLabelText('Name'), 'laptop');
    await press(user, 'Create');
    await waitFor(() => expect(posted).toHaveLength(1));
    // Behind the dialog, so not for a pointer.
    screen.getByText('Leave').click();
    await closed();
    expect(queryClient.isMutating()).toBe(1);
    release();
    // The list is asked again only after a success.
    expect(await screen.findByText('laptop')).toBeTruthy();
    expect(cached(queryClient)).not.toContain('SECRETSECRET');
    await waitFor(() => expect(queryClient.getMutationCache().getAll()).toEqual([]));
    expect(cached(queryClient)).not.toContain('SECRETSECRET');
    expect(document.body.innerHTML).not.toContain('SECRETSECRET');
  });

  it('stays on a press outside of the dialog, which closes the dialog before', async () => {
    const { user } = await openDialog();
    await press(user, USE_TOKEN);
    await pressOutside(user);
    await closed();
    await user.click(screen.getByRole('button', { name: 'Open' }));
    await screen.findByRole('dialog');
    await press(user, USE_TOKEN);
    await createToken(user);
    await pressOutside(user);
    expectOpen();
    expect(value('Connect command').includes(TOKEN)).toBe(true);
    await user.keyboard('{Escape}');
    await closed();
    expect(document.body.innerHTML.includes('SECRETSECRET')).toBe(false);
    // The next opening has no value to keep.
    await user.click(screen.getByRole('button', { name: 'Open' }));
    await screen.findByRole('dialog');
    await pressOutside(user);
    await closed();
  });

  it('whose answer is lost may be there: the list is read again', async () => {
    const { user } = await openDialog({ browser: false });
    const made: TokenSummary = {
      id: 't1',
      name: 'made-anyway',
      prefix: 'sk_abcd',
      createdAt: '2026-10-30T10:00:00Z',
      lastUsedAt: null,
      revokedAt: null,
      expiresAt: '2027-01-28T10:00:00.000Z',
    };
    server.use(
      http.post('/api/tokens', () => {
        server.use(http.get('/api/tokens', () => HttpResponse.json([made])));
        return HttpResponse.error();
      }),
    );
    await user.type(dialog().getByLabelText('Name'), 'laptop');
    await press(user, 'Create');
    expect(
      await dialog().findByText('A token may have been created: check the list.'),
    ).toBeTruthy();
    expect(await screen.findByText('made-anyway')).toBeTruthy();
    expect(value('Name')).toBe('laptop');
  });

  it.each(['Cancel', 'Escape', 'a press outside'])(
    'is not made by the form that fades out after %s',
    async (how) => {
      const { user, posted, queryClient } = await openDialog({ browser: false });
      const fading = screen.getByRole('dialog');
      await user.type(dialog().getByLabelText('Name'), 'laptop');
      if (how === 'Escape') fireEvent.keyDown(fading, { key: 'Escape' });
      else if (how === 'Cancel') fireEvent.click(dialog().getByRole('button', { name: how }));
      else fireEvent.click(document.querySelector('[data-slot="dialog-overlay"]')!);
      expect(fading.dataset).toHaveProperty('closed');
      fireEvent.submit(fading.querySelector('form')!);
      await closed();
      await waitFor(() => expect(queryClient.isMutating()).toBe(0));
      expect(posted).toEqual([]);
    },
  );

  it('closes without a question, and opens empty the next time', async () => {
    const { user } = await openDialog();
    await press(user, USE_TOKEN);
    await choose(user, 'Cursor');
    await createToken(user);
    await user.keyboard('{Escape}');
    await closed();
    await user.click(screen.getByRole('button', { name: 'Open' }));
    await screen.findByRole('dialog');
    expect(value('Connect command')).toBe(COMMAND);
    await press(user, USE_TOKEN);
    expect(value('Name')).toBe('');
  });
});

describe('the focus after closing', () => {
  it('goes back to the button that opened the dialog', async () => {
    const { user } = await openDialog();
    dialog().getByRole('button', { name: USE_TOKEN }).focus();
    await user.keyboard('{Escape}');
    await closed();
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Open' })),
    );
  });

  it('goes to the page when that button is gone', async () => {
    const { user } = await openDialog({ opener: 'goes' });
    await press(user, 'Close');
    await closed();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('main')));
  });
});
