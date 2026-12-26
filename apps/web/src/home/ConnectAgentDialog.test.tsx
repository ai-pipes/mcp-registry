import { CreateTokenRequest, type TokenSummary } from '@mcp/contracts';
import type { QueryClient } from '@tanstack/react-query';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { useRef, useState } from 'react';
import { describe, expect, it } from 'vite-plus/test';
import { useTokens } from '@/api/queries.ts';
import { errorResponse, server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ConnectAgentDialog } from './ConnectAgentDialog.tsx';

const TOKEN = 'sk_abcdSECRETSECRET';
const ADDRESS = `${window.location.origin}/mcp`;
const COMMAND = `claude mcp add --transport http mcp-registry ${ADDRESS}`;
const HEADER = `Authorization: Bearer ${TOKEN}`;
const USE_TOKEN = 'My agent has no browser, use a token';
const USE_BROWSER = 'Sign in through the browser instead';

/** A page with the button that opens the dialog and the person's tokens. */
function Page({ browser, opener = 'stays' }: { browser: boolean; opener?: 'stays' | 'goes' }) {
  const [open, setOpen] = useState(false);
  const [off, setOff] = useState(false);
  const [left, setLeft] = useState(false);
  const main = useRef<HTMLElement>(null);
  const tokens = useTokens();
  return (
    <main ref={main} tabIndex={-1}>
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
      <button type="button" onClick={() => setOff(true)}>
        Browser sign-in is off
      </button>
      <button type="button" onClick={() => setLeft(true)}>
        Leave
      </button>
      {!left && (
        <ConnectAgentDialog
          open={open}
          onClose={() => setOpen(false)}
          browser={browser && !off}
          fallbackFocus={main}
        />
      )}
    </main>
  );
}

async function openDialog({
  browser = true,
  opener,
}: { browser?: boolean; opener?: 'stays' | 'goes' } = {}) {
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
  const app = renderWithApp(<Page browser={browser} {...(opener && { opener })} />);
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
const closed = () => waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

async function createToken(user: User) {
  await user.type(dialog().getByLabelText('Name'), 'laptop');
  await press(user, 'Create');
  await dialog().findByText('The token is shown only once');
}

/** JSON leaves out what an error says. */
const withErrors = (_key: string, held: unknown) =>
  held instanceof Error ? Object.assign({ text: String(held), cause: held.cause }, held) : held;

/** Everything both caches hold. */
const cached = (client: QueryClient) =>
  JSON.stringify(
    [
      client
        .getQueryCache()
        .getAll()
        .map((q) => [q.queryKey, q.state]),
      client
        .getMutationCache()
        .getAll()
        .map((m) => m.state),
    ],
    withErrors,
  );

describe('signing in through the browser', () => {
  it('Claude Code gets a command and the way to its sign-in', async () => {
    const { user } = await openDialog();
    expect(dialog().getByRole('radio', { name: 'Claude Code' })).toHaveProperty(
      'ariaChecked',
      'true',
    );
    expect(value('Connect command')).toBe(COMMAND);
    expect(dialog().getByText(/type \/mcp in Claude Code/)).toBeTruthy();
    await press(user, 'Copy: Connect command');
    expect(await navigator.clipboard.readText()).toBe(COMMAND);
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
        `Add an MCP server with this address in the settings of ${name}. If it supports sign-in to MCP servers, it opens your browser. If not, use a token.`,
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

  it('when it turns out to be off, the token takes its place and the focus stays inside', async () => {
    const { user } = await openDialog();
    dialog().getByRole('button', { name: USE_TOKEN }).focus();
    // Behind the dialog, so not for a pointer.
    screen.getByText('Browser sign-in is off').click();
    expect(await dialog().findByLabelText('Name')).toBeTruthy();
    expect(dialog().queryByRole('button', { name: USE_TOKEN })).toBeNull();
    expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true);
    await user.keyboard('{Escape}');
    await closed();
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

  it('asks for a name and a whole number of days before it sends anything', async () => {
    const { user, posted } = await openDialog({ browser: false });
    await press(user, 'Create');
    expect(dialog().getByLabelText('Name').getAttribute('aria-describedby')).toBe(
      dialog().getByText('Enter a name').id,
    );
    await user.type(dialog().getByLabelText('Name'), ' laptop ');
    const days = dialog().getByLabelText('Expires in (days)');
    await user.type(days, '1.5');
    await press(user, 'Create');
    expect(days.getAttribute('aria-describedby')).toBe(
      dialog().getByText('Enter a whole number of days').id,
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
    await user.type(dialog().getByLabelText('Expires in (days)'), '500');
    await press(user, 'Create');
    const refusal = await dialog().findByText('days: must be from 1 to 90');
    expect(dialog().getByLabelText('Expires in (days)').getAttribute('aria-describedby')).toBe(
      refusal.id,
    );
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
