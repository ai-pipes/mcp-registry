import { UpdateServerRequest, type AuthInput, type ServerView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { cached } from '../../../test/cached.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import {
  answerPut,
  changedBar,
  isOff,
  mountServer,
  noChangedBar,
  PATH,
  tabLink,
  type ServerApp,
} from '../../../test/serverGateway.tsx';
import { silentConnections } from '../../../test/silentConnections.ts';

const SECRET = `${PATH}/secret`;
const TYPED = 'typed-value-1';
const shared = (over: Partial<ServerView> = {}): Partial<ServerView> => ({
  auth: { kind: 'shared_secret', header: 'Authorization', template: 'Bearer {secret}' },
  secretSet: true,
  ...over,
});
type OAuth = Extract<AuthInput, { kind: 'oauth_user' }>['oauth'];
const oauth = (over: Partial<OAuth> = {}, view: Partial<ServerView> = {}): Partial<ServerView> => ({
  auth: {
    kind: 'oauth_user',
    header: 'Authorization',
    template: 'Bearer {secret}',
    oauth: {
      authorizeUrl: 'https://idp.example/authorize',
      tokenUrl: 'https://idp.example/token',
      clientId: 'cid',
      scopes: ['read'],
      ...over,
    },
  },
  secretSet: true,
  ...view,
});

const mount = (view: Partial<ServerView> = {}) => mountServer({ view, search: '?tab=settings' });
const field = (name: string) => screen.findByLabelText<HTMLInputElement>(name);
const button = (name: string) => screen.findByRole('button', { name });
const save = () => button('Save settings');
const press = async ({ user }: ServerApp) => user.click(await save());
async function fill({ user }: ServerApp, name: string, value: string) {
  const input = await field(name);
  await user.clear(input);
  if (value !== '') await user.type(input, value);
}
const choose = async ({ user }: ServerApp, name: string) =>
  user.click(await screen.findByRole('radio', { name }));
/** The error under a field. */
const errorOf = (input: HTMLElement) =>
  input.getAttribute('aria-invalid') === 'true'
    ? document.getElementById(input.getAttribute('aria-describedby')?.split(' ')[0] ?? '')
        ?.textContent
    : null;
/** What the settings tell; the page may have an alert of its own, that it is out of date. */
const alertText = async () => {
  const form = (await save()).closest('form');
  return (await within(form!).findByRole('alert')).textContent;
};
const LOST = /Somebody else changed where the key goes, so the one you typed was not sent/;
const ONLY_SETTINGS =
  /^The settings are saved, but the key is not\. Somebody else changed where the key goes/;
/** What is told of the typed key stands under its field, which has the focus, and nowhere else. */
async function toldAtTheKey(text: RegExp) {
  const input = await field('Key');
  await waitFor(() => expect(errorOf(input)).toMatch(text));
  expect(screen.getAllByText(LOST)).toHaveLength(1);
  const alerts = within(input.closest('form')!).queryAllByRole('alert');
  expect(alerts.map((alert) => alert.textContent).join()).not.toContain('the key');
  await waitFor(() => expect(document.activeElement).toBe(input));
}
const saved = () => screen.findByText('Settings saved');
const isClean = async () => expect(isOff(await save())).toBe(true);

describe('the settings of a server', () => {
  it('are shown as they are saved, with nothing to save', async () => {
    mount(shared({ timeoutMs: 1500, dailyLimit: 5, newTools: 'hide' }));
    expect((await field('Name')).value).toBe('Gitea');
    expect((await field('Description')).value).toBe('Git hosting');
    expect((await field('Address')).value).toBe('https://gitea.example.com/mcp');
    expect((await field('Calls a day for each person')).value).toBe('5');
    expect((await field('Stop waiting for a call after, seconds')).value).toBe('1.5');
    expect(
      screen
        .getByRole('switch', { name: 'Hide new tools until I check them' })
        .getAttribute('aria-checked'),
    ).toBe('true');
    expect(screen.getByText('The settings are saved.')).toBeTruthy();
    await isClean();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    // The access is another tab.
    expect(screen.queryByRole('radio', { name: 'Only some groups and people' })).toBeNull();
  });

  it('are sent with the latest access and version, and then there is nothing to save', async () => {
    const app = mount();
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Stop waiting for a call after, seconds', '1.5');
    await fill(app, 'Calls a day for each person', '20');
    await app.user.click(screen.getByRole('switch', { name: 'Hide new tools until I check them' }));
    const access = { kind: 'groups' as const, groups: ['analytics'] };
    app.gateway.change({ access });
    await press(app);
    await saved();
    expect(app.sent.at(-1)).toMatchObject({
      name: 'Gitea two',
      timeoutMs: 1500,
      dailyLimit: 20,
      newTools: 'hide',
      access,
      version: 1,
    });
    expect(noChangedBar()).toBe(true);
    await isClean();
  });

  it('what is typed outlives another tab, is marked there, and leaving asks', async () => {
    const app = mount();
    await fill(app, 'Name', 'Gitea two');
    await app.user.click(tabLink('Access'));
    await button('Save access');
    await app.user.click(tabLink('Settings, unsaved changes'));
    expect((await field('Name')).value).toBe('Gitea two');
    await app.user.click(screen.getByRole('link', { name: 'Servers' }));
    await screen.findByRole('alertdialog');
  });

  it('"Undo" shows what is saved, drops the typed key, and the settings take the focus', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    await app.user.click(await button('Undo'));
    expect((await field('Name')).value).toBe('Gitea');
    expect((await field('Key')).value).toBe('');
    expect(document.activeElement).toBe(screen.getByRole('form', { name: 'Settings' }));
    await isClean();
  });

  it('a save makes the servers, their failures and the connections out of date', async () => {
    const app = mount();
    const keys = [queryKeys.servers, queryKeys.failingServers, queryKeys.connections];
    await fill(app, 'Name', 'Gitea two');
    for (const key of keys) app.queryClient.setQueryData(key, []);
    await press(app);
    await saved();
    await waitFor(() =>
      expect(keys.map((key) => app.queryClient.getQueryState(key)?.isInvalidated)).toEqual([
        true,
        true,
        true,
      ]),
    );
  });

  it.each([
    ['saved', undefined, 'Settings saved'],
    ['refused', () => errorResponse(500, 'internal'), 'The settings were not saved'],
  ])('%s: it does not wait for the connections of the menu', async (_, answer, told) => {
    const app = mountServer({ search: '?tab=settings', beside: silentConnections() });
    await fill(app, 'Name', 'Gitea two');
    if (answer) answerPut(answer);
    await press(app);
    await screen.findByText(told);
    await waitFor(() => expect(screen.queryByText('Saving…')).toBeNull());
    await fill(app, 'Name', 'Gitea three');
    expect(isOff(await save())).toBe(false);
  });
});

describe('the fields of the way to sign in', () => {
  it('stand under the one that is chosen', async () => {
    const app = mount();
    const labels = ['Key', 'Client ID', 'Client secret', 'Authorize address', 'Callback address'];
    const shown = () => labels.filter((label) => screen.queryByLabelText(label) !== null);
    await choose(app, 'A shared key');
    expect(shown()).toEqual(['Key']);
    expect(await button('How the key is sent')).toBeTruthy();
    await choose(app, 'Their own token');
    expect(shown()).toEqual([]);
    expect(await button('How the token is sent')).toBeTruthy();
    await choose(app, 'Their own account');
    expect(shown()).toEqual(labels.slice(1));
    expect(await button('More OAuth settings')).toBeTruthy();
    await choose(app, 'No sign-in');
    expect(shown()).toEqual([]);
    expect(screen.queryByRole('button', { name: /is sent$/ })).toBeNull();
  });

  it('the callback address is there to copy', async () => {
    const app = mount(oauth());
    const url = `${window.location.origin}/api/connections/callback`;
    const callback = await field('Callback address');
    expect(callback.value).toBe(url);
    expect(callback.readOnly).toBe(true);
    await app.user.click(await button('Copy: Callback address'));
    expect(await navigator.clipboard.readText()).toBe(url);
  });

  it('arrow keys in a field do not choose another way', async () => {
    const app = mount(shared());
    await app.user.click(await field('Key'));
    await app.user.keyboard('{ArrowDown}{ArrowRight}{ArrowUp}{ArrowLeft}');
    expect(document.activeElement).toBe(await field('Key'));
    await isClean();
  });

  it('a typed key does not become the secret of another way', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    await choose(app, 'Their own account');
    expect((await field('Client secret')).value).toBe('');
    await choose(app, 'A shared key');
    await isClean();
  });

  it('a whole OAuth application is sent: scopes, revoke address and parameters, an empty one left out', async () => {
    const app = mount(oauth({}, { secretSet: false }));
    await fill(app, 'Scopes', 'YouTrack, Hub  x');
    await app.user.click(await button('More OAuth settings'));
    await fill(app, 'Revoke address', ' https://idp.example/revoke ');
    const more = await button('Add a parameter');
    await app.user.click(more);
    await app.user.click(more);
    await app.user.click(more);
    await fill(app, 'Name 1', 'access_type');
    await fill(app, 'Value 1', 'v1');
    await fill(app, 'Name 3', 'prompt');
    await app.user.click(await button('Remove parameter 3'));
    expect(screen.queryByLabelText('Name 3')).toBeNull();
    await press(app);
    await saved();
    expect(app.sent[0]?.auth).toMatchObject({
      oauth: {
        scopes: ['YouTrack', 'Hub', 'x'],
        revokeUrl: 'https://idp.example/revoke',
        extraAuthorizeParams: { access_type: 'v1' },
      },
    });
  });

  it('a parameter with a value and no name is refused at its name', async () => {
    const app = mount(oauth({ extraAuthorizeParams: { access_type: 'offline' } }));
    await app.user.click(await button('Add a parameter'));
    await fill(app, 'Value 2', 'consent');
    await press(app);
    const name = await field('Name 2');
    await waitFor(() => expect(errorOf(name)).toBe('Enter a name or remove it'));
    expect(errorOf(await field('Name 1'))).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(name));
    expect(app.sent).toEqual([]);
    await fill(app, 'Name 2', 'prompt');
    await press(app);
    await saved();
    expect(app.sent[0]?.auth).toMatchObject({
      oauth: { extraAuthorizeParams: { access_type: 'offline', prompt: 'consent' } },
    });
  });
});

const expanded = async (name: string) => (await button(name)).getAttribute('aria-expanded');

describe('the folded settings', () => {
  it('are closed while they are the usual ones, and opened by hand', async () => {
    const app = mount(oauth());
    expect(await expanded('How the token is sent')).toBe('false');
    expect(await expanded('More OAuth settings')).toBe('false');
    expect(screen.queryByLabelText('Header')).toBeNull();
    await app.user.click(await button('How the token is sent'));
    expect((await field('Header')).value).toBe('Authorization');
    // The usual value again, while it is typed, does not close them.
    await fill(app, 'Header', 'X-Key');
    await fill(app, 'Header', 'Authorization');
    expect((await field('Header')).value).toBe('Authorization');
  });

  it('are open when one differs from the usual', async () => {
    mount(oauth({ extraAuthorizeParams: { access_type: 'offline' } }));
    expect(await expanded('More OAuth settings')).toBe('true');
    expect((await field('Name 1')).value).toBe('access_type');
    expect(await expanded('How the token is sent')).toBe('false');
  });

  it('open for an error inside, also after they were folded, and the field takes the focus', async () => {
    const app = mount(shared());
    await app.user.click(await button('How the key is sent'));
    await fill(app, 'Header', 'Host');
    await app.user.click(await button('How the key is sent'));
    expect(screen.queryByLabelText('Header')).toBeNull();
    answerPut(() => errorResponse(422, 'invalid_auth', 'header name Host is reserved'));
    await press(app);
    const header = await field('Header');
    expect(errorOf(header)).toBe('header name Host is reserved');
    await waitFor(() => expect(document.activeElement).toBe(header));
    // Folded by hand, it opens again for another refusal only, not for an edit elsewhere.
    await app.user.click(await button('How the key is sent'));
    await fill(app, 'Name', 'Gitea two');
    expect(await expanded('How the key is sent')).toBe('false');
    answerPut(() => errorResponse(422, 'invalid_auth', 'header name Host is reserved'));
    await press(app);
    await field('Header');
  });
});

describe('errors', () => {
  it('of the page stand under their fields, the first takes the focus, nothing is sent', async () => {
    const app = mount();
    await fill(app, 'Name', '');
    await fill(app, 'Address', 'not-a-url');
    await fill(app, 'Calls a day for each person', 'many');
    await fill(app, 'Stop waiting for a call after, seconds', '601');
    await press(app);
    expect(errorOf(await field('Name'))).toBe('Required field');
    expect(errorOf(await field('Address'))).toBe('Enter a valid http(s) address');
    expect(errorOf(await field('Calls a day for each person'))).toMatch(/^Enter a whole number/);
    expect(errorOf(await field('Stop waiting for a call after, seconds'))).toMatch(
      /^From 1 to 600 seconds/,
    );
    expect(document.activeElement).toBe(await field('Name'));
    expect(app.sent).toEqual([]);
    // Each goes with a change of its own field.
    await fill(app, 'Name', 'Gitea');
    expect(errorOf(await field('Name'))).toBeNull();
    expect(errorOf(await field('Address'))).toBeTruthy();
    expect(document.activeElement).toBe(await field('Name'));
  });

  it.each([
    ['invalid_auth', 'the openid scope is not supported for upstream OAuth', 'Scopes'],
    ['invalid_request', 'url: must be an http(s) URL', 'Address'],
    [
      'invalid_request',
      'timeoutMs: must be an integer from 1000 to 600000',
      'Stop waiting for a call after, seconds',
    ],
  ])('of the server (%s: %s) stand under %s', async (code, message, label) => {
    const app = mount(oauth());
    await fill(app, 'Name', 'Gitea two');
    answerPut(() => errorResponse(422, code, message));
    await press(app);
    await waitFor(async () => expect(errorOf(await field(label))).toBeTruthy());
    expect(errorOf(await field(label))).not.toMatch(/000/);
    expect(screen.queryByText('Settings saved')).toBeNull();
  });

  it.each([
    ['about no field', 'invalid_access', 'list at most 100 people', 'list at most 100 people'],
    ['unknown', 'forbidden', 'x', 'Server error (422)'],
  ])('%s is over the button', async (_, code, message, told) => {
    const app = mount();
    await fill(app, 'Name', 'Gitea two');
    answerPut(() => errorResponse(422, code, message));
    await press(app);
    expect(await alertText()).toContain('The settings were not saved');
    expect(await alertText()).toContain(told);
    expect((await field('Name')).value).toBe('Gitea two');
  });

  it.each([
    ['whose answer was lost', () => HttpResponse.error()],
    ['that failed in the gateway', () => errorResponse(500, 'internal')],
  ])('a save %s is not denied while nobody knows', async (_, respond) => {
    const app = mount();
    await fill(app, 'Name', 'Gitea two');
    server.use(
      http.get(PATH, () => HttpResponse.error()),
      http.put(PATH, async ({ request }) => {
        app.gateway.save(UpdateServerRequest.parse(await request.json()));
        return respond();
      }),
    );
    await press(app);
    expect(await alertText()).toContain('may or may not be saved');
    expect(screen.queryByText(/were not saved/)).toBeNull();
    // What was stored all the same is nobody else's change.
    server.use(http.get(PATH, () => HttpResponse.json(app.gateway.view)));
    await app.user.type(await field('Name'), '!');
    await app.refresh();
    expect(noChangedBar()).toBe(true);
    expect((await field('Name')).value).toBe('Gitea two!');
  });
});

describe('the key', () => {
  it('says "Saved" and is empty; the typed one is unsaved', async () => {
    const app = mount(shared());
    expect((await field('Key')).value).toBe('');
    expect(screen.getByText('Saved')).toBeTruthy();
    expect(screen.getByText(/Leave empty to keep the saved one/)).toBeTruthy();
    await fill(app, 'Key', TYPED);
    expect(screen.getByText('You have unsaved changes.')).toBeTruthy();
    expect(isOff(await save())).toBe(false);
    expect(tabLink('Settings, unsaved changes')).toBeTruthy();
  });

  it('alone is sent alone, after a look at where it goes', async () => {
    const app = mount(shared({ secretSet: false }));
    await fill(app, 'Key', TYPED);
    app.log.length = 0;
    await press(app);
    expect(await screen.findByText('The key is saved')).toBeTruthy();
    expect(app.log.slice(0, 3)).toEqual(['read', 'secret', 'read']);
    expect(app.sent).toEqual([]);
    expect(screen.getByText('Saved')).toBeTruthy();
    expect((await field('Key')).value).toBe('');
    await isClean();
  });

  it('goes after the settings, and the next save has the version it made', async () => {
    const app = mount(shared());
    await fill(app, 'Address', 'https://new.example/mcp');
    await fill(app, 'Key', TYPED);
    app.log.length = 0;
    await press(app);
    await saved();
    expect(app.log.slice(0, 4)).toEqual(['settings', 'read', 'secret', 'read']);
    expect(app.log.filter((what) => what === 'secret')).toHaveLength(1);
    expect(screen.getByText('Saved')).toBeTruthy();
    expect(screen.queryByText(/was cleared/)).toBeNull();
    await fill(app, 'Name', 'Gitea two');
    await press(app);
    await waitFor(() => expect(app.sent).toHaveLength(2));
    expect(app.sent.map(({ version }) => version)).toEqual([0, 2]);
    expect(noChangedBar()).toBe(true);
  });

  it('is not sent where somebody else has moved it meanwhile', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    app.gateway.change({ url: 'https://theirs.example/mcp' });
    await press(app);
    await toldAtTheKey(LOST);
    expect(app.log).not.toContain('secret');
    expect((await field('Key')).value).toBe('');
    expect((await field('Address')).value).toBe('https://theirs.example/mcp');
    // Typed again, now that the address is seen, it goes.
    await fill(app, 'Key', TYPED);
    await press(app);
    expect(await screen.findByText('The key is saved')).toBeTruthy();
  });

  it.each([
    ['and tells of the move', () => undefined],
    ['and is from before the move', (view: ServerView) => view],
  ])('is not sent when a save of the access overlaps the read before it %s', async (_, early) => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    await app.user.click(tabLink(/^Access/));
    await app.user.click(await screen.findByRole('radio', { name: 'Only some groups and people' }));
    await app.user.type(screen.getByRole('combobox', { name: 'Groups' }), 'dev{Enter}');
    const before = early(app.gateway.view);
    app.gateway.change({ url: 'https://theirs.example/mcp' });
    let refuseAccess!: () => void;
    const accessHeld = new Promise<void>((resolve) => (refuseAccess = resolve));
    let answerRead!: () => void;
    const readHeld = new Promise<void>((resolve) => (answerRead = resolve));
    let reads = 0;
    server.use(
      http.put(PATH, async ({ request }) => {
        const body = UpdateServerRequest.parse(await request.json());
        await accessHeld;
        return app.gateway.save(body);
      }),
      http.get(PATH, async () => {
        reads += 1;
        if (reads > 1) return HttpResponse.json(app.gateway.view);
        await readHeld;
        return HttpResponse.json(before ?? app.gateway.view);
      }),
    );
    await app.user.click(await button('Save access'));
    await app.user.click(tabLink(/^Settings/));
    await press(app);
    await waitFor(() => expect(reads).toBe(1));
    refuseAccess();
    await waitFor(() => expect(screen.getByText('theirs.example')).toBeTruthy());
    answerRead();
    await waitFor(async () => expect((await field('Key')).value).toBe(''));
    expect(app.log).not.toContain('secret');
    await toldAtTheKey(LOST);
  });

  it('is not sent when the server cannot be read', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    server.use(http.get(PATH, () => HttpResponse.error()));
    await press(app);
    expect(await screen.findByText('The key you typed was not sent')).toBeTruthy();
    expect(app.log).not.toContain('secret');
  });

  it.each([
    ['saved', () => new HttpResponse(null, { status: 204 })],
    ['refused', () => errorResponse(422, 'invalid_server', 'secret must be non-blank')],
  ])('is in no cache while the settings are saved, and none once it is %s', async (_, answer) => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    const holds: (() => void)[] = [];
    const hold = () => new Promise<void>((resolve) => holds.push(resolve));
    server.use(
      http.put(PATH, async ({ request }) => {
        const body = UpdateServerRequest.parse(await request.json());
        await hold();
        return app.gateway.save(body);
      }),
      http.put(SECRET, async () => {
        await hold();
        return answer();
      }),
    );
    await press(app);
    await waitFor(() => expect(holds).toHaveLength(1));
    const isHeld = () => cached(app.queryClient).includes(TYPED);
    expect(isHeld()).toBe(false);
    holds[0]!();
    await waitFor(() => expect(holds).toHaveLength(2));
    expect(isHeld()).toBe(true); // not vacuous: it is there while it is sent
    holds[1]!();
    await waitFor(() => expect(isHeld()).toBe(false));
    await waitFor(async () => expect((await field('Key')).value).toBe(''));
    expect(app.router.state.location.search).toBe('?tab=settings');
  });

  it('is sent, and kept nowhere, when the page is left before the settings are saved', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(PATH, async ({ request }) => {
        const body = UpdateServerRequest.parse(await request.json());
        await held;
        return app.gateway.save(body);
      }),
    );
    await press(app);
    app.unmount();
    release();
    await waitFor(() => expect(app.log).toContain('secret'));
    await waitFor(() => expect(cached(app.queryClient).includes(TYPED)).toBe(false));
  });

  it('refused after the settings were saved: says just that, and goes alone the next time', async () => {
    const app = mount(shared());
    await fill(app, 'Address', 'https://new.example/mcp');
    await fill(app, 'Key', TYPED);
    server.use(
      http.put(SECRET, () => errorResponse(422, 'invalid_server', 'secret must be non-blank'), {
        once: true,
      }),
    );
    await press(app);
    expect(await alertText()).toContain('The settings are saved, but the key is not');
    expect(screen.queryByText('Settings saved')).toBeNull();
    const key = await field('Key');
    expect(key.value).toBe('');
    // At the field too: the message over the button may be out of sight.
    expect(errorOf(key)).toBe(
      'The settings are saved, but the key is not: secret must be non-blank',
    );
    await waitFor(() => expect(document.activeElement).toBe(key));
    // The real state: the new address, and no key.
    expect((await field('Address')).value).toBe('https://new.example/mcp');
    expect(screen.queryByText('Saved')).toBeNull();
    expect(screen.queryByText('The settings are saved.')).toBeNull();
    await fill(app, 'Key', `${TYPED}2`);
    await press(app);
    expect(await screen.findByText('The key is saved')).toBeTruthy();
    expect(app.sent).toHaveLength(1);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(noChangedBar()).toBe(true);
    await isClean();
  });

  it('refused while an earlier one is kept: that one is not taken for it', async () => {
    const app = mount(oauth());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Client secret', TYPED);
    server.use(http.put(SECRET, () => errorResponse(409, 'server_conflict', 'changed')));
    await press(app);
    expect(await alertText()).toContain('The settings are saved, but the client secret is not');
    expect(await alertText()).toContain('The one saved now is not the one you typed');
    expect(screen.queryByText(/Reload the page/)).toBeNull();
    expect(screen.getByText('Saved')).toBeTruthy();
  });

  it.each([
    ['lost', false, () => HttpResponse.error(), 'had no saved key when this page asked again'],
    ['lost', true, () => HttpResponse.error(), 'may or may not be saved'],
    ['a failure', true, () => errorResponse(500, 'internal'), 'may or may not be saved'],
  ])('whose answer is %s (stored: %s) is not denied', async (_, stored, respond, told) => {
    const app = mount(shared());
    await fill(app, 'Address', 'https://new.example/mcp');
    await fill(app, 'Key', TYPED);
    server.use(
      http.put(SECRET, () => {
        if (stored) app.gateway.change({ secretSet: true });
        return respond();
      }),
    );
    await press(app);
    const text = await alertText();
    expect(text).toContain('The settings are saved, but the gateway did not confirm the key');
    expect(text).toContain(told);
    expect(text).not.toContain('the key is not');
    expect((await field('Key')).value).toBe('');
    expect(screen.queryByText('Saved') !== null).toBe(stored);
  });

  it.each([
    ['refused', () => errorResponse(422, 'invalid_auth', 'header name Host is reserved')],
    ['lost', () => HttpResponse.error()],
  ])('is not sent when the save of the settings is %s, and that is said', async (_, respond) => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    answerPut(respond);
    await press(app);
    expect(await alertText()).toContain('The key you typed was not sent. Enter it again.');
    // And in the bar with the button, which is always in sight.
    expect(screen.getByText('The key you typed was not sent')).toBeTruthy();
    expect(app.log).not.toContain('secret');
    expect((await field('Key')).value).toBe('');
    expect((await field('Name')).value).toBe('Gitea two');
    await fill(app, 'Key', TYPED);
    expect(screen.queryByText(/was not sent/)).toBeNull();
  });

  it('that was not sent is not called a client secret once another way is chosen', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    answerPut(() => errorResponse(500, 'internal'));
    await press(app);
    await screen.findByText('The key you typed was not sent');
    await choose(app, 'Their own account');
    expect(screen.queryByText(/was not sent/)).toBeNull();
    // What is told of the settings stays.
    expect(await alertText()).toContain('The settings were not saved');
  });

  it('after a failure the lists are read again too: the settings were saved', async () => {
    const app = mount(shared());
    const keys = [queryKeys.servers, queryKeys.failingServers, queryKeys.connections];
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    for (const key of keys) app.queryClient.setQueryData(key, []);
    server.use(http.put(SECRET, () => errorResponse(500, 'internal')));
    await press(app);
    await alertText();
    await waitFor(() =>
      expect(keys.every((key) => app.queryClient.getQueryState(key)?.isInvalidated)).toBe(true),
    );
  });
});

describe('a key that a save clears', () => {
  const NEEDS_KEY = 'This server needs a key';

  it('is asked for over the page when it was not entered, until it is', async () => {
    const app = mount(shared());
    await fill(app, 'Address', OWN);
    await press(app);
    await saved();
    expect(await screen.findByText(NEEDS_KEY)).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toContain('Needs a key');
    await fill(app, 'Key', TYPED);
    await press(app);
    await screen.findByText('The key is saved');
    await waitFor(() => expect(screen.queryByText(NEEDS_KEY)).toBeNull());
    expect(screen.getByRole('heading', { level: 1 }).textContent).toContain('Working');
  });

  it('is not asked for while the new one is on its way', async () => {
    const app = mount(shared());
    await fill(app, 'Address', OWN);
    await fill(app, 'Key', TYPED);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(SECRET, async () => {
        await held;
        app.gateway.change({ secretSet: true });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    await press(app);
    // The settings are saved, the key is not yet.
    await screen.findByText('own.example');
    expect(screen.queryByText(NEEDS_KEY)).toBeNull();
    release();
    await saved();
    expect(screen.queryByText(NEEDS_KEY)).toBeNull();
  });

  it('is told before the save, and not once a new one is typed', async () => {
    const app = mount(shared());
    await fill(app, 'Address', 'https://new.example/mcp');
    expect(screen.getByText(/saving clears the key/)).toBeTruthy();
    expect(screen.queryByText(/Leave empty to keep/)).toBeNull();
    await fill(app, 'Key', TYPED);
    expect(screen.queryByText(/saving clears the key/)).toBeNull();
  });

  it('is told for the client ID and the token address of OAuth, not for the address', async () => {
    const app = mount(oauth());
    await fill(app, 'Address', 'https://new.example/mcp');
    await fill(app, 'Authorize address', 'https://new.example/a');
    expect(screen.queryByText(/saving clears/)).toBeNull();
    await fill(app, 'Client ID', 'other');
    expect(screen.getByText(/saving clears it/)).toBeTruthy();
  });

  it.each(['Their own account', 'Their own token', 'No sign-in'])(
    'is told for the way "%s"',
    async (way) => {
      const app = mount(shared());
      await choose(app, way);
      expect(screen.getByText('Another way of signing in clears the saved key.')).toBeTruthy();
    },
  );

  it('is told after the save, until it is entered', async () => {
    const app = mount(shared());
    await fill(app, 'Address', 'https://new.example/mcp');
    await press(app);
    await saved();
    expect(await screen.findByText(/The saved one was cleared/)).toBeTruthy();
    expect(screen.getByText(/Agents cannot use this server until you enter the key/)).toBeTruthy();
    expect(screen.queryByText('Saved')).toBeNull();
    await fill(app, 'Name', 'Gitea two');
    await press(app);
    await waitFor(() => expect(app.sent).toHaveLength(2));
    expect(screen.getByText(/The saved one was cleared/)).toBeTruthy();
    await fill(app, 'Key', TYPED);
    await press(app);
    await screen.findByText('The key is saved');
    await waitFor(() => expect(screen.queryByText(/The saved one was cleared/)).toBeNull());
  });

  it('is not told of another way of signing in than the one that is saved', async () => {
    const app = mount(shared());
    await choose(app, 'No sign-in');
    await press(app);
    await saved();
    await choose(app, 'A shared key');
    await field('Key');
    expect(screen.queryByText(/The saved one was cleared/)).toBeNull();
  });

  it('a key cleared by a new address says nothing of the client secret', async () => {
    const app = mount(shared());
    await fill(app, 'Address', OWN);
    await press(app);
    await saved();
    await screen.findByText(/The saved one was cleared/);
    await choose(app, 'Their own account');
    await fill(app, 'Client ID', 'cid');
    expect(screen.queryByText(/The saved one was cleared/)).toBeNull();
    expect(screen.getByText(/^Go on without one/)).toBeTruthy();
  });

  it('a missing client secret is no alarm, only a hint', async () => {
    mount(oauth({}, { secretSet: false }));
    expect(
      await screen.findByText('Go on without one only if the service gave you none.'),
    ).toBeTruthy();
    expect(screen.queryByText(/was cleared|clears/)).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

const A = 'https://gitea.example.com/mcp';
const THEIRS = 'https://theirs.example/mcp';
const OWN = 'https://own.example/mcp';

describe('a typed key and where it goes', () => {
  it('is dropped, and that is said, when somebody else moves the address under it', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    app.gateway.change({ url: THEIRS });
    await app.refresh();
    expect(await screen.findByText(LOST)).toBeTruthy();
    expect((await field('Address')).value).toBe(THEIRS);
    expect((await field('Key')).value).toBe('');
    expect(screen.getByText('The key you typed was not sent')).toBeTruthy();
    // It was nobody's press: who types elsewhere stays there.
    expect(document.activeElement).not.toBe(screen.getByRole('form', { name: 'Settings' }));
    await fill(app, 'Name', 'Gitea two');
    await press(app);
    await saved();
    expect(app.log).not.toContain('secret');
    // Typed for the new address, it goes.
    await fill(app, 'Key', TYPED);
    expect(screen.queryByText(LOST)).toBeNull();
    await press(app);
    await screen.findByText('The key is saved');
  });

  it('does not become the client secret when somebody else goes over to OAuth', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    app.gateway.change(oauth());
    await app.refresh();
    expect((await field('Client secret')).value).toBe('');
    expect(screen.getByText(LOST)).toBeTruthy();
    await fill(app, 'Name', 'Gitea two');
    await press(app);
    await saved();
    expect(app.log).not.toContain('secret');
  });

  it('is told as lost also where the new way has no field for it', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    app.gateway.change({ auth: { kind: 'none' }, secretSet: false });
    await app.refresh();
    expect(await screen.findByText(LOST)).toBeTruthy();
    expect(screen.queryByLabelText('Key')).toBeNull();
  });

  it('goes to the own new address, typed after it', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    await fill(app, 'Address', OWN);
    await app.refresh();
    await press(app);
    await saved();
    expect(app.log).toContain('secret');
    expect(app.gateway.view).toMatchObject({ url: OWN, secretSet: true });
  });

  it('goes back to the address it was typed for with "Save over it"', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    app.gateway.change({ url: THEIRS });
    await app.refresh();
    const bar = await changedBar();
    expect((await field('Key')).value).toBe(TYPED);
    await app.user.click(bar.getByRole('button', { name: 'Save over it' }));
    await saved();
    expect(app.log).toContain('secret');
    expect(app.gateway.view).toMatchObject({ url: A, secretSet: true });
  });

  it.each([
    ['the own address it was typed for', OWN],
    ['the saved address, chosen again since', A],
  ])('goes to %s with "Save over it"', async (_, to) => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Address', OWN);
    await fill(app, 'Key', TYPED);
    await fill(app, 'Address', to);
    app.gateway.change({ url: THEIRS });
    await app.refresh();
    const bar = await changedBar();
    await app.user.click(bar.getByRole('button', { name: 'Save over it' }));
    await saved();
    expect(app.log).toContain('secret');
    expect(app.gateway.view).toMatchObject({ url: to, secretSet: true });
  });

  it('nothing is sent when both the address and where it was meant for are others now', async () => {
    const app = mount(shared());
    await fill(app, 'Key', TYPED);
    await fill(app, 'Address', OWN);
    app.gateway.change({ url: THEIRS });
    await app.refresh();
    const bar = await changedBar();
    await app.user.click(bar.getByRole('button', { name: 'Save over it' }));
    expect(await screen.findByText(LOST)).toBeTruthy();
    expect((await field('Key')).value).toBe('');
    expect(app.sent).toEqual([]);
    expect(app.log).not.toContain('secret');
    // Typed while that is on the screen, it goes to the own address.
    await fill(app, 'Key', TYPED);
    await app.user.click(bar.getByRole('button', { name: 'Save over it' }));
    await saved();
    expect(app.gateway.view).toMatchObject({ url: OWN, secretSet: true });
  });

  it('is not sent when a refused version turns out to have another address', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    app.gateway.change({ url: THEIRS });
    await press(app);
    await changedBar();
    expect(app.log).not.toContain('secret');
    expect(app.gateway.view.url).toBe(THEIRS);
  });

  it('is not sent when the server that was saved has another address', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    answerPut(() => {
      app.gateway.change({ name: 'Gitea two', url: THEIRS });
      return HttpResponse.json(app.gateway.view);
    });
    await press(app);
    await toldAtTheKey(ONLY_SETTINGS);
    expect(app.log).not.toContain('secret');
  });

  it('is told over the button when the way of signing in that came has no field for it', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    server.use(
      http.put(PATH, async ({ request }) => {
        const answer = app.gateway.save(UpdateServerRequest.parse(await request.json()));
        app.gateway.change({ auth: { kind: 'none' }, secretSet: false });
        return answer;
      }),
    );
    await press(app);
    expect(await alertText()).toContain('The settings are saved, but the key is not');
    await waitFor(() => expect(screen.queryByLabelText('Key')).toBeNull());
    expect(screen.queryByText(LOST)).toBeNull();
    expect(app.log).not.toContain('secret');
  });

  it('is not sent when the address was moved before the answer about the settings came', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(PATH, async ({ request }) => {
        const answer = app.gateway.save(UpdateServerRequest.parse(await request.json()));
        await held;
        return answer;
      }),
    );
    await press(app);
    await waitFor(() => expect(app.gateway.view.version).toBe(1));
    app.gateway.change({ url: THEIRS });
    await app.refresh();
    await waitFor(() => expect(screen.getByText('theirs.example')).toBeTruthy());
    release();
    await toldAtTheKey(ONLY_SETTINGS);
    expect(app.log).not.toContain('secret');
    expect((await field('Key')).value).toBe('');
    // The change of the name is saved: nothing is left to choose between.
    expect(noChangedBar()).toBe(true);
    expect((await field('Name')).value).toBe('Gitea two');
    expect((await field('Address')).value).toBe(THEIRS);
    await isClean();
  });

  it('is not sent when the server cannot be read after the settings were saved', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    server.use(http.get(PATH, () => HttpResponse.error()));
    await press(app);
    const text = await alertText();
    expect(text).toContain('The settings are saved, but the key is not');
    expect(text).toContain('could not check that the address is still the same');
    expect(app.log).not.toContain('secret');
    expect(app.gateway.view.name).toBe('Gitea two');
  });

  it('goes to an own address that was pasted with a tab inside', async () => {
    const app = mount(shared());
    await fill(app, 'Address', 'https://own.exa\tmple/m\tcp');
    await fill(app, 'Key', TYPED);
    await press(app);
    await saved();
    expect(app.log).toContain('secret');
    expect(app.gateway.view).toMatchObject({ url: OWN, secretSet: true });
    expect(noChangedBar()).toBe(true);
    expect((await field('Address')).value).toBe(OWN);
    await isClean();
  });

  it('typed while the own new address is saved, is not taken for one that somebody moved', async () => {
    const app = mount(shared());
    await fill(app, 'Key', 'first');
    await fill(app, 'Address', OWN);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(PATH, async ({ request }) => {
        const body = UpdateServerRequest.parse(await request.json());
        await held;
        return app.gateway.save(body);
      }),
    );
    await press(app);
    await app.user.type(await field('Key'), '-and-more', { initialSelectionStart: 5 });
    release();
    await saved();
    await waitFor(() => expect(screen.queryByText('Saving…')).toBeNull());
    expect((await field('Key')).value).toBe('first-and-more');
    expect(screen.queryByText(LOST)).toBeNull();
    app.log.length = 0;
    await press(app);
    await screen.findByText('The key is saved');
    expect(app.log).toContain('secret');
  });
});

/** Somebody else changed the server while a description was typed here, and it was saved. */
async function meetChange(theirs: Partial<ServerView>) {
  const app = mount(shared());
  await fill(app, 'Description', 'Mine');
  app.gateway.change(theirs);
  await press(app);
  return { app, bar: await changedBar() };
}

describe('the settings and the changes of others', () => {
  it('names what differs and never their values, and writes nothing', async () => {
    const { app, bar } = await meetChange({ url: 'https://theirs.example/mcp', dailyLimit: 7 });
    expect(bar.getByText(/Address, Calls a day for each person/)).toBeTruthy();
    expect(bar.queryByText(/theirs\.example/)).toBeNull();
    expect(app.gateway.view.description).toBe('Git hosting');
    expect((await field('Description')).value).toBe('Mine');
    await isClean();
  });

  it('a change that comes with a refresh while one types is told, and nothing typed is lost', async () => {
    const app = mount(shared());
    const description = await field('Description');
    await app.user.clear(description);
    await app.user.type(description, 'Mi');
    app.gateway.change({ name: 'Theirs' });
    await app.refresh();
    expect((await changedBar()).getByText(/Different now: Name\./)).toBeTruthy();
    expect(document.activeElement).toBe(description);
    await app.user.keyboard('ne');
    expect((await field('Description')).value).toBe('Mine');
    expect(isOff(await save())).toBe(true);
    expect(app.sent).toEqual([]);
  });

  it('"Save over it" warns of the key by the latest server, and then saves over it', async () => {
    const { app, bar } = await meetChange({ url: 'https://theirs.example/mcp' });
    expect(screen.getByText(/saving clears the key/)).toBeTruthy();
    await app.user.click(bar.getByRole('button', { name: 'Save over it' }));
    await saved();
    expect(app.gateway.view).toMatchObject({
      url: 'https://gitea.example.com/mcp',
      description: 'Mine',
    });
    expect(await screen.findByText(/The saved one was cleared/)).toBeTruthy();
    expect(noChangedBar()).toBe(true);
  });

  it('"Drop my changes" shows theirs and sends nothing', async () => {
    const { app, bar } = await meetChange({ name: 'Theirs' });
    const before = app.sent.length;
    await app.user.click(bar.getByRole('button', { name: 'Drop my changes' }));
    expect((await field('Name')).value).toBe('Theirs');
    expect((await field('Description')).value).toBe('Git hosting');
    expect(app.sent).toHaveLength(before);
    expect(document.activeElement).toBe(screen.getByRole('form', { name: 'Settings' }));
  });

  it('a key typed for the save that met them was not sent, and the bar says so', async () => {
    const app = mount(shared());
    await fill(app, 'Description', 'Mine');
    await fill(app, 'Key', TYPED);
    app.gateway.change({ name: 'Theirs' });
    await press(app);
    const bar = await changedBar();
    expect(bar.getByText(/The key you typed was not sent\. Enter it again\./)).toBeTruthy();
    expect(app.log).not.toContain('secret');
    expect((await field('Key')).value).toBe('');
  });

  it('a key that somebody else set or removed is no conflict, and is told as it is now', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    app.gateway.change({ secretSet: false });
    await app.refresh();
    await waitFor(() => expect(screen.queryByText('Saved')).toBeNull());
    expect(noChangedBar()).toBe(true);
    expect(screen.queryByText(/was cleared/)).toBeNull();
    await press(app);
    await saved();
  });

  it('turning the server off keeps what is typed and is no conflict', async () => {
    const app = mount(shared());
    await fill(app, 'Name', 'Gitea two');
    await fill(app, 'Key', TYPED);
    await app.user.click(await button('Turn off'));
    const question = await screen.findByRole('alertdialog', { name: 'Turn off Gitea?' });
    await app.user.click(within(question).getByRole('button', { name: 'Turn off' }));
    await screen.findByText('This server is turned off');
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect((await field('Name')).value).toBe('Gitea two');
    expect((await field('Key')).value).toBe(TYPED);
    await press(app);
    await saved();
    expect(app.sent).toMatchObject([{ version: 1, name: 'Gitea two' }]);
    expect(app.gateway.view.secretSet).toBe(true);
  });
});
