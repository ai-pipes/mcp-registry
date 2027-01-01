import type { TokenSummary } from '@mcp/contracts';
import { onlineManager } from '@tanstack/react-query';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http, type HttpResponseResolver } from 'msw';
import { afterEach, beforeEach, describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { cached } from '../../test/cached.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { TokensPage } from './TokensPage.tsx';

const SECRET = 'sk_newSECRETSECRET';
const LAPTOP: TokenSummary = {
  id: 'a',
  name: 'laptop',
  prefix: 'sk_a',
  createdAt: '2026-10-01T10:00:00Z',
  lastUsedAt: null,
  revokedAt: null,
  expiresAt: '2099-01-01T00:00:00Z',
};
const created = () =>
  HttpResponse.json(
    { id: 'n', prefix: 'sk_newS', token: SECRET, expiresAt: '2027-01-28T10:00:00.000Z' },
    { status: 201 },
  );
const serveTokens = (...tokens: TokenSummary[]) =>
  server.use(http.get('/api/tokens', () => HttpResponse.json(tokens)));

beforeEach(() => {
  signIn('member', 'u1', 'https://tools.example.com/mcp');
  serveTokens(LAPTOP);
});
afterEach(() => onlineManager.setOnline(true));

const open = () =>
  renderWithApp(
    <AuthProvider>
      <TokensPage />
    </AuthProvider>,
    { route: '/tokens' },
  );
type User = ReturnType<typeof open>['user'];

const dialog = () => within(screen.getByRole('dialog'));
const press = (user: User, name: string) => user.click(dialog().getByRole('button', { name }));
const pressOutside = (user: User) =>
  user.click(document.querySelector('[data-slot="dialog-overlay"]')!);
/** A dialog that closes is on the page a moment longer. */
const expectOpen = () => expect(screen.getByRole('dialog').dataset).toHaveProperty('open');
const closed = () => waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
const errorOf = (field: HTMLElement) =>
  field
    .getAttribute('aria-describedby')
    ?.split(' ')
    .map((id) => document.getElementById(id)?.textContent);
/** Never the value itself: the message of a failure would quote it. */
const isShown = () =>
  screen.queryByLabelText<HTMLInputElement>('Token')?.value === SECRET &&
  document.body.innerHTML.includes('SECRETSECRET');
const isKept = ({ queryClient }: ReturnType<typeof open>) =>
  document.body.innerHTML.includes('SECRETSECRET') || cached(queryClient).includes('SECRETSECRET');

describe.each([
  {
    what: 'a new token',
    opener: 'Create a token',
    path: '/api/tokens',
    field: 'Works for, days',
    refused: 'days',
    submit: 'Create',
    failed: 'The token could not be created',
    title: 'New token',
  },
  {
    what: 'a renewed token',
    opener: 'Renew token laptop',
    path: '/api/tokens/a/rotate',
    field: 'The old token keeps working for, hours',
    refused: 'graceHours',
    submit: 'Renew',
    failed: 'The token could not be renewed',
    title: 'New token “laptop”',
  },
])('$what', ({ opener, path, field, refused, submit, failed, title }) => {
  const answer = (resolver: HttpResponseResolver) => server.use(http.post(path, resolver));
  const form = async (user: User) => {
    await user.click(await screen.findByRole('button', { name: opener }));
    await screen.findByRole('dialog');
    const name = dialog().queryByLabelText('Name');
    if (name) await user.type(name, 'ci');
  };
  const show = async (user: User) => {
    await form(user);
    await press(user, submit);
    await dialog().findByText('The token is shown only once');
  };

  it('has a title of its own, takes the focus and says that it is shown once', async () => {
    answer(created);
    const { user } = open();
    await show(user);
    expect(screen.getByRole('dialog', { name: title })).toBeTruthy();
    expect(isShown()).toBe(true);
    expect(dialog().getByText('Copy it now. Later you see only how it starts.')).toBeTruthy();
    expect(dialog().getByText('Where will you use it?')).toBeTruthy();
    const group = dialog().getByRole('group', { name: 'The token is shown only once' });
    expect(document.activeElement === group).toBe(true);
  });

  it('stays on a press outside, and is forgotten after Done', async () => {
    answer(created);
    const app = open();
    await show(app.user);
    await pressOutside(app.user);
    expectOpen();
    expect(isShown()).toBe(true);
    await press(app.user, 'Done');
    await closed();
    await waitFor(() => expect(app.queryClient.getMutationCache().getAll()).toEqual([]));
    expect(isKept(app)).toBe(false);
    // The next opening has none, and a press outside closes it.
    await form(app.user);
    expect(isKept(app)).toBe(false);
    await pressOutside(app.user);
    await closed();
  });

  it('is forgotten after Escape', async () => {
    answer(created);
    const app = open();
    await show(app.user);
    await app.user.keyboard('{Escape}');
    await closed();
    await waitFor(() => expect(app.queryClient.getMutationCache().getAll()).toEqual([]));
    expect(isKept(app)).toBe(false);
  });

  it('a press outside closes the form', async () => {
    const { user } = open();
    await form(user);
    await pressOutside(user);
    await closed();
  });

  it('nothing closes the dialog while the request runs, and a second press sends none', async () => {
    let calls = 0;
    let send!: () => void;
    const held = new Promise<void>((resolve) => (send = resolve));
    answer(async () => {
      calls += 1;
      await held;
      return created();
    });
    const { user } = open();
    await form(user);
    const sent = dialog().getByLabelText(field).closest('form')!;
    // Both before the page is drawn again.
    fireEvent.submit(sent);
    fireEvent.submit(sent);
    await waitFor(() => expect(calls).toBe(1));
    fireEvent.submit(sent);
    await user.keyboard('{Escape}');
    await pressOutside(user);
    expectOpen();
    expect(dialog().getByRole('button', { name: 'Cancel' })).toHaveProperty('disabled', true);
    send();
    await dialog().findByText('The token is shown only once');
    expect(calls).toBe(1);
  });

  it('a refusal of the number is under its field, in words, and takes the focus', async () => {
    answer(() => errorResponse(422, 'invalid_request', `${refused}: must be from 1 to 9\u200B`));
    const { user } = open();
    await form(user);
    const number = dialog().getByLabelText(field);
    await user.clear(number);
    await user.type(number, '20');
    await press(user, submit);
    await waitFor(() => expect(errorOf(number)).toContain('Must be from 1 to 9U+200B'));
    expect(screen.getByRole('dialog').textContent).not.toContain(`${refused}:`);
    expect(dialog().queryByRole('alert')).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(number));
    await user.type(number, '{Backspace}');
    expect(number.getAttribute('aria-invalid')).toBeNull();
  });

  it('a lost answer is not called a failure, and the list is read again', async () => {
    answer(() => {
      serveTokens(LAPTOP, { ...LAPTOP, id: 'b', name: 'made-anyway' });
      return HttpResponse.error();
    });
    const { user } = open();
    await form(user);
    await press(user, submit);
    const alert = within(await dialog().findByRole('alert'));
    expect(alert.getByText('The gateway did not answer')).toBeTruthy();
    expect(alert.getByText('A token may have been created: check the list.')).toBeTruthy();
    expect(alert.queryByText(failed)).toBeNull();
    expect(await screen.findByText('made-anyway')).toBeTruthy();
    // It is still true when the person changes the form.
    await user.type(dialog().getByLabelText(field), '1');
    expect(dialog().getByRole('alert')).toBeTruthy();
  });

  it('offline it fails at once, and nothing is sent later by itself', async () => {
    let calls = 0;
    answer(() => {
      calls += 1;
      return HttpResponse.error();
    });
    const { user } = open();
    await form(user);
    onlineManager.setOnline(false);
    await press(user, submit);
    expect(await dialog().findByText('The gateway did not answer')).toBeTruthy();
    await user.keyboard('{Escape}');
    await closed();
    serveTokens(LAPTOP, { ...LAPTOP, id: 'b', name: 'read-online' });
    onlineManager.setOnline(true);
    expect(await screen.findByText('read-online')).toBeTruthy();
    expect(calls).toBe(1);
  });

  it('a refusal is told once: by the focus that comes to the field, or else in words', async () => {
    answer(() => errorResponse(422, 'invalid_request', `${refused}: must be from 1 to 9`));
    const { user } = open();
    await form(user);
    const said = dialog().getByRole('status');
    const number = dialog().getByLabelText(field);
    await user.clear(number);
    await user.type(number, '20{Enter}');
    await waitFor(() => expect(said.textContent).toBe('Must be from 1 to 9'));
    await user.type(number, '1');
    expect(said.textContent).toBe('');
    await press(user, submit);
    await waitFor(() => expect(errorOf(number)).toContain('Must be from 1 to 9'));
    await waitFor(() => expect(document.activeElement).toBe(number));
    expect(said.textContent).toBe('');
  });

  it('an error of the server is a failure', async () => {
    answer(() => errorResponse(500, 'internal'));
    const { user } = open();
    await form(user);
    await press(user, submit);
    const alert = within(await dialog().findByRole('alert'));
    expect(alert.getByText(failed)).toBeTruthy();
    expect(alert.queryByText(/may have been created/)).toBeNull();
    // It can be sent again.
    answer(created);
    await press(user, submit);
    await dialog().findByText('The token is shown only once');
  });
});

describe('the form of a new token', () => {
  it('shows both errors at once, with the focus in the first field, and sends nothing', async () => {
    let calls = 0;
    server.use(
      http.post('/api/tokens', () => {
        calls += 1;
        return created();
      }),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Create a token' }));
    await screen.findByRole('dialog');
    const name = dialog().getByLabelText('Name');
    const days = dialog().getByLabelText('Works for, days');
    await user.type(days, 'soon');
    await press(user, 'Create');
    expect(errorOf(name)).toContain('Enter a name');
    expect(errorOf(days)).toContain('Enter a whole number of days, 1 or more');
    expect(document.activeElement).toBe(name);
    await user.type(name, 'ci');
    expect(name.getAttribute('aria-invalid')).toBeNull();
    expect(days.getAttribute('aria-invalid')).toBe('true');
    await press(user, 'Create');
    expect(document.activeElement).toBe(days);
    expect(calls).toBe(0);
  });
});

it('a renewal tells which tokens it replaces, with the hidden characters of their name', async () => {
  serveTokens({ ...LAPTOP, name: 'lap\u200Btop' });
  server.use(http.post('/api/tokens/a/rotate', created));
  const { user } = open();
  await user.click(await screen.findByRole('button', { name: 'Renew token lapU+200Btop' }));
  const question = await screen.findByRole('dialog', { name: 'Renew token “lapU+200Btop”?' });
  expect(question.textContent).toContain(
    'It replaces every token named “lapU+200Btop” that still works.',
  );
  await press(user, 'Renew');
  expect(await screen.findByRole('dialog', { name: 'New token “lapU+200Btop”' })).toBeTruthy();
});

it('a renewal counts the tokens it replaces when there are several', async () => {
  serveTokens(
    LAPTOP,
    { ...LAPTOP, id: 'b', createdAt: '2026-10-02T10:00:00Z' },
    { ...LAPTOP, id: 'c', revokedAt: '2026-10-03T10:00:00Z' },
    { ...LAPTOP, id: 'd', name: 'ci' },
  );
  const view = open();
  const { user } = view;
  await user.click((await screen.findAllByRole('button', { name: 'Renew token laptop' }))[0]!);
  const question = await screen.findByRole('dialog');
  expect(question.textContent).toContain(
    'It replaces every token named “laptop” that still works, 2 now. Give it to your agents before the old ones stop.',
  );
  // The number of an earlier answer may be another one by now.
  server.use(http.get('/api/tokens', () => errorResponse(400, 'invalid')));
  await act(() => view.queryClient.refetchQueries({ queryKey: queryKeys.tokens }));
  await waitFor(() => expect(question.textContent).toContain('that still works. Give it'));
});

describe('a dialog that fades out still says what it was about', () => {
  it('the renewal', async () => {
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Renew token laptop' }));
    const question = await screen.findByRole('dialog');
    fireEvent.click(within(question).getByRole('button', { name: 'Cancel' }));
    expect(question.dataset).toHaveProperty('closed');
    expect(question.textContent).toContain('Renew token “laptop”?');
  });

  it('the question before a revoke', async () => {
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Revoke token laptop' }));
    const question = await screen.findByRole('alertdialog');
    fireEvent.click(within(question).getByRole('button', { name: 'Cancel' }));
    expect(question.dataset).toHaveProperty('closed');
    expect(question.textContent).toContain('Revoke token “laptop”?');
    expect(question.textContent).toContain('stops working at once');
  });
});
