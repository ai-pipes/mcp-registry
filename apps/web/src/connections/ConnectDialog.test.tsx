import type { ConnectionSummary } from '@mcp/contracts';
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { useRef, useState, type RefObject } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { useHandOverFocus } from '@/lib/focus.ts';
import { redirectTo } from '@/lib/navigate.ts';
import { notify } from '@/lib/notify.ts';
import { errorResponse, server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ConnectDialog } from './ConnectDialog.tsx';

vi.mock('@/lib/navigate.ts', () => ({ redirectTo: vi.fn() }));

type Status = ConnectionSummary['status'];

const TOKEN = 'typed-value-1';
const target = { base: '/api/connections', listKey: ['list'] };

const services: ConnectionSummary[] = [
  { server: 'gitlab', name: 'GitLab', authKind: 'oauth_user', status: 'missing' },
  { server: 'jira', name: 'Jira', authKind: 'pat_user', status: 'missing' },
  { server: 'wiki', name: 'Wiki', authKind: 'pat_user', status: 'missing' },
];

let saved: string[];
let list: () => Promise<ConnectionSummary[]>;

beforeEach(() => {
  vi.mocked(redirectTo).mockClear();
  saved = [];
  list = () => Promise.resolve(services);
});

function Row({
  name,
  heir,
  onOpen,
}: {
  name: string;
  heir: RefObject<HTMLElement | null>;
  onOpen: () => void;
}) {
  const row = useRef<HTMLLIElement>(null);
  useHandOverFocus(row, heir);
  return (
    <li ref={row}>
      <button type="button" onClick={onOpen}>
        {`Open ${name}`}
      </button>
    </li>
  );
}

/** A list with a button for every service that is not connected, as on the page. */
function Page() {
  const { data } = useQuery({ queryKey: target.listKey, queryFn: () => list() });
  const [open, setOpen] = useState<string | null>(null);
  const listRef = useRef<HTMLUListElement>(null);
  const found = data?.find((s) => s.server === open);
  return (
    <>
      <ul ref={listRef} tabIndex={-1} aria-label="Services">
        {data
          ?.filter((s) => s.status !== 'ready')
          .map((s) => (
            <Row key={s.server} name={s.name} heir={listRef} onOpen={() => setOpen(s.server)} />
          ))}
      </ul>
      <ConnectDialog
        // A new object with every render, as a page that derives it from its list gives.
        service={found ? { ...found, slug: found.server } : null}
        target={target}
        fallbackFocus={listRef}
        onClose={() => setOpen(null)}
        onSaved={(name) => {
          saved.push(name);
          notify.success(`${name} is ready`);
        }}
      />
    </>
  );
}

async function openDialog(name: string) {
  const app = renderWithApp(<Page />);
  await app.user.click(await screen.findByRole('button', { name: `Open ${name}` }));
  return { ...app, dialog: await screen.findByRole('dialog') };
}

const field = () => screen.getByLabelText<HTMLInputElement>('Your Jira token');
const button = (name: string) => screen.getByRole('button', { name });
const closed = () => waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

/** Everything both caches hold. */
function cached(client: QueryClient) {
  return JSON.stringify([
    client
      .getQueryCache()
      .getAll()
      .map((q) => [q.queryKey, q.state]),
    client
      .getMutationCache()
      .getAll()
      .map((m) => m.state),
  ]);
}

/** Answers `method path` only when told to; `calls` are the bodies received. */
function held(method: 'post' | 'put', path: string) {
  const calls: unknown[] = [];
  let answer!: (response: Response) => void;
  const answered = new Promise<Response>((resolve) => (answer = resolve));
  server.use(
    http[method](path, async ({ request }) => {
      calls.push(await request.text());
      return answered;
    }),
  );
  return { calls, answer };
}

/** The browser shows the page: as it was left (`persisted`) or loaded anew. */
function showPage(persisted: boolean) {
  act(() => {
    window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted }));
  });
}

describe('signing in through the page of the service', () => {
  const START = '/api/connections/gitlab/start';
  const url = 'https://gitlab.example.com/oauth/authorize?x=1';

  it('tells what happens, asks once and leaves', async () => {
    const start = held('post', START);
    const { user, dialog } = await openDialog('GitLab');
    expect(within(dialog).getByRole('heading', { name: 'Sign in to GitLab' })).toBeTruthy();
    expect(dialog.textContent).toContain('GitLab opens in this tab');
    expect(dialog.textContent).toContain('you come back here');
    await user.dblClick(button('Continue to GitLab'));
    await user.click(await screen.findByRole('button', { name: 'Opening GitLab…' }));
    start.answer(HttpResponse.json({ url }));
    await waitFor(() => expect(redirectTo).toHaveBeenCalledWith(url));
    // The browser is on its way: still nothing to press.
    await user.click(button('Opening GitLab…'));
    expect(start.calls).toHaveLength(1);
    expect(redirectTo).toHaveBeenCalledTimes(1);
  });

  it('a refusal is shown in the dialog, which stays open for another try', async () => {
    server.use(http.post(START, () => errorResponse(400, 'invalid_auth_kind')));
    const { user, dialog } = await openDialog('GitLab');
    await user.click(button('Continue to GitLab'));
    expect((await within(dialog).findByRole('alert')).textContent).toContain('Connection failed');
    expect(redirectTo).not.toHaveBeenCalled();
    server.use(http.post(START, () => HttpResponse.json({ url })));
    await user.click(button('Continue to GitLab'));
    await waitFor(() => expect(redirectTo).toHaveBeenCalledWith(url));
  });

  it('an answer that comes after Cancel takes nobody away', async () => {
    const start = held('post', START);
    const { user, queryClient } = await openDialog('GitLab');
    await user.click(button('Continue to GitLab'));
    await waitFor(() => expect(start.calls).toHaveLength(1));
    await user.click(button('Cancel'));
    await closed();
    start.answer(HttpResponse.json({ url }));
    await waitFor(() => expect(queryClient.isMutating()).toBe(0));
    expect(redirectTo).not.toHaveBeenCalled();
  });

  it('a page the browser brings back from its memory offers the button again', async () => {
    server.use(http.post(START, () => HttpResponse.json({ url })));
    const { user } = await openDialog('GitLab');
    await user.click(button('Continue to GitLab'));
    await screen.findByRole('button', { name: 'Opening GitLab…' });
    await waitFor(() => expect(redirectTo).toHaveBeenCalledTimes(1));
    showPage(false);
    expect(button('Opening GitLab…')).toBeTruthy();
    showPage(true);
    await user.click(await screen.findByRole('button', { name: 'Continue to GitLab' }));
    await waitFor(() => expect(redirectTo).toHaveBeenCalledTimes(2));
  });
});

const PAT = '/api/connections/jira/pat';
const ok = () => new HttpResponse(null, { status: 204 });

async function closeWhileSaving() {
  const put = held('put', PAT);
  const app = await openDialog('Jira');
  await app.user.type(field(), `${TOKEN}{Enter}`);
  await waitFor(() => expect(put.calls).toHaveLength(1));
  // Not "Cancel": the token is on its way and closing does not call it back.
  await app.user.click(await screen.findByRole('button', { name: 'Close' }));
  await closed();
  // Another service meanwhile: the late answer must leave it alone.
  await app.user.click(button('Open Wiki'));
  await app.user.type(await screen.findByLabelText('Your Wiki token'), 'other');
  return { ...app, put };
}

const untouched = () =>
  expect(screen.getByLabelText<HTMLInputElement>('Your Wiki token').value).toBe('other');

describe('connecting with a personal token', () => {
  it('has a secret field that says what happens to the token', async () => {
    const { dialog } = await openDialog('Jira');
    expect(within(dialog).getByRole('heading', { name: 'Connect Jira' })).toBeTruthy();
    expect(dialog.textContent).toContain('encrypted and not shown again');
    expect(field().type).toBe('password');
    expect(field().getAttribute('autocomplete')).toBe('off');
    expect(field().maxLength).toBe(4096);
    await waitFor(() => expect(document.activeElement).toBe(field()));
  });

  it('does not send an empty token', async () => {
    const put = held('put', PAT);
    const { user } = await openDialog('Jira');
    await user.click(button('Connect'));
    expect(await screen.findByText('Paste a token first.')).toBeTruthy();
    expect(field().getAttribute('aria-invalid')).toBe('true');
    await user.type(field(), 'a');
    expect(screen.queryByText('Paste a token first.')).toBeNull();
    expect(put.calls).toHaveLength(0);
  });

  it('sends the token as typed, tells the page and forgets it', async () => {
    const put = held('put', PAT);
    const { user, queryClient } = await openDialog('Jira');
    await user.type(field(), ` ${TOKEN} {Enter}{Enter}`);
    await waitFor(() => expect(put.calls).toEqual([JSON.stringify({ token: ` ${TOKEN} ` })]));
    put.answer(ok());
    await closed();
    expect(saved).toEqual(['Jira']);
    expect(put.calls).toHaveLength(1);
    await waitFor(() => expect(cached(queryClient)).not.toContain(TOKEN));
    await user.click(button('Open Jira'));
    expect((await screen.findByLabelText<HTMLInputElement>('Your Jira token')).value).toBe('');
  });

  it('a refusal is under the field, and the token stays in the field alone', async () => {
    server.use(http.put(PAT, () => errorResponse(500, 'internal')));
    const { user, queryClient } = await openDialog('Jira');
    await user.type(field(), `${TOKEN}{Enter}`);
    const refusal = await screen.findByRole('alert');
    expect(field().getAttribute('aria-describedby')?.split(' ')).toContain(refusal.id);
    expect(field().value).toBe(TOKEN);
    await waitFor(() => expect(cached(queryClient)).not.toContain(TOKEN));
    expect(saved).toEqual([]);
    server.use(http.put(PAT, ok));
    await user.click(button('Connect'));
    await closed();
    expect(saved).toEqual(['Jira']);
  });

  it('a refusal refreshes the list too, and keeps its text and the token', async () => {
    server.use(http.put(PAT, () => errorResponse(500, 'internal')));
    const { user, queryClient } = await openDialog('Jira');
    let asked = 0;
    list = () => {
      asked += 1;
      return Promise.resolve(services.map((s) => ({ ...s, status: 'expired' satisfies Status })));
    };
    await user.type(field(), `${TOKEN}{Enter}`);
    const refusal = await screen.findByRole('alert');
    await waitFor(() => expect(asked).toBe(1));
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(refusal.isConnected).toBe(true);
    expect(field().value).toBe(TOKEN);
    expect(cached(queryClient)).not.toContain(TOKEN);
  });

  it.each(['Escape', 'Cancel'])('%s closes and forgets the token', async (way) => {
    const { user, queryClient } = await openDialog('Jira');
    await user.type(field(), TOKEN);
    await (way === 'Escape' ? user.keyboard('{Escape}') : user.click(button('Cancel')));
    await closed();
    await waitFor(() => expect(document.activeElement).toBe(button('Open Jira')));
    expect(cached(queryClient)).not.toContain(TOKEN);
    await user.click(button('Open Jira'));
    expect((await screen.findByLabelText<HTMLInputElement>('Your Jira token')).value).toBe('');
  });

  it('the focus goes to the list when the button that opened the dialog is gone', async () => {
    server.use(
      http.put(PAT, () => {
        list = () =>
          Promise.resolve(services.map((s) => ({ ...s, status: 'ready' satisfies Status })));
        return ok();
      }),
    );
    const { user } = await openDialog('Jira');
    await user.type(field(), `${TOKEN}{Enter}`);
    await closed();
    await waitFor(() => expect(screen.queryByText('Open Jira')).toBeNull());
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('list', { name: 'Services' })),
    );
  });

  it('does not wait for the list, and the focus stays when the button goes after closing', async () => {
    let refreshed!: (rows: ConnectionSummary[]) => void;
    server.use(
      http.put(PAT, () => {
        list = () => new Promise((resolve) => (refreshed = resolve));
        return ok();
      }),
    );
    const { user, queryClient } = await openDialog('Jira');
    await user.type(field(), `${TOKEN}{Enter}`);
    await closed();
    expect(saved).toEqual(['Jira']);
    expect(queryClient.isFetching({ queryKey: target.listKey })).toBe(1);
    await waitFor(() => expect(document.activeElement).toBe(button('Open Jira')));
    act(() => refreshed(services.filter((s) => s.server !== 'jira')));
    await waitFor(() => expect(screen.queryByText('Open Jira')).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole('list', { name: 'Services' }));
  });

  it('a failed background request leaves the dialog and the field alone', async () => {
    const { user, queryClient } = await openDialog('Jira');
    const input = field();
    await user.type(input, TOKEN);
    list = () => Promise.reject(new Error('down'));
    await act(() => queryClient.invalidateQueries({ queryKey: target.listKey }));
    await waitFor(() => expect(queryClient.getQueryState(target.listKey)?.status).toBe('error'));
    list = () => Promise.resolve(services.map((s) => ({ ...s })));
    await act(() => queryClient.invalidateQueries({ queryKey: target.listKey }));
    expect(input.isConnected).toBe(true);
    expect(input.value).toBe(TOKEN);
    expect(document.activeElement).toBe(input);
  });

  describe('closed while the token is being saved', () => {
    it('a success refreshes the list and is told', async () => {
      const { put, queryClient } = await closeWhileSaving();
      const asked = vi.fn(() => Promise.resolve(services));
      list = asked;
      put.answer(ok());
      expect(await screen.findByText('Jira is ready')).toBeTruthy();
      expect(asked).toHaveBeenCalledTimes(1);
      await waitFor(() => expect(cached(queryClient)).not.toContain(TOKEN));
      untouched();
    });

    it('a refusal is told', async () => {
      const { put, queryClient } = await closeWhileSaving();
      put.answer(errorResponse(500, 'internal'));
      expect(await screen.findAllByText(/The token for Jira was not saved\./)).not.toHaveLength(0);
      expect(saved).toEqual([]);
      await waitFor(() => expect(cached(queryClient)).not.toContain(TOKEN));
      untouched();
    });
  });
});

describe('a service that was connected before', () => {
  it.each<[string, Status, string, string]>([
    ['GitLab', 'expired', 'Sign in to GitLab again', 'opens in this tab'],
    ['GitLab', 'ready', 'Sign in to GitLab again', 'opens in this tab'],
    ['Jira', 'expired', 'Replace the token for Jira', 'no longer works'],
    ['Jira', 'ready', 'Replace the token for Jira', 'takes the place of the saved one'],
  ])('%s, %s: %s', async (name, status, title, text) => {
    const row = services.find((s) => s.name === name)!;
    renderWithApp(
      <ConnectDialog
        service={{ slug: row.server, name, authKind: row.authKind, status }}
        target={target}
        onClose={() => {}}
        onSaved={() => {}}
      />,
    );
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('heading', { name: title })).toBeTruthy();
    expect(dialog.textContent).toContain(text);
  });
});
