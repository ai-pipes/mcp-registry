import {
  SetStatusRequest,
  UpdateServerRequest,
  type AccessInput,
  type AdminTool,
  type PersonServers,
  type ServerView,
} from '@mcp/contracts';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { adminTool, serverView, userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { ServerPage } from './ServerPage.tsx';

const ANNA = '11111111-1111-4111-8111-111111111111';
const PATH = '/api/servers/gitea';
const SOMEONE = 'Someone else changed this server meanwhile';
const open = (...groups: string[]): AccessInput => ({ kind: 'groups', groups });

/** A gateway that keeps the server and refuses an edit of another version. */
function mount({
  view = {},
  tools = [],
  search = '?tab=access',
}: { view?: Partial<ServerView>; tools?: AdminTool[]; search?: string } = {}) {
  const sent: UpdateServerRequest[] = [];
  const gateway = {
    view: serverView({ version: 0, lastSyncAt: '2026-12-24T10:00:00Z', ...view }),
    /** What somebody else does, or the gateway itself. */
    change: (over: Partial<ServerView>) => {
      const { version } = gateway.view;
      gateway.view = {
        ...gateway.view,
        ...(version !== undefined && { version: version + 1 }),
        ...over,
      };
    },
    save: ({ version, ...fields }: UpdateServerRequest) => {
      if (version !== undefined && version !== gateway.view.version) {
        return errorResponse(409, 'server_conflict', 'server "gitea" was changed meanwhile');
      }
      gateway.change(fields);
      return HttpResponse.json(gateway.view);
    },
  };
  server.use(
    http.get('/api/groups/known', () => HttpResponse.json(['dev', 'ops'])),
    http.get('/api/groups', () => HttpResponse.json([])),
    http.get('/api/users', () => HttpResponse.json([userSummary({ id: ANNA })])),
    http.get(PATH, () => HttpResponse.json(gateway.view)),
    http.get(`${PATH}/tools`, () => HttpResponse.json(tools)),
    http.post(`${PATH}/status`, async ({ request }) => {
      gateway.change(SetStatusRequest.parse(await request.json()));
      return new HttpResponse(null, { status: 204 });
    }),
    http.put(PATH, async ({ request }) => {
      const body = UpdateServerRequest.parse(await request.json());
      sent.push(body);
      return gateway.save(body);
    }),
  );
  const app = renderWithApp(
    [
      { path: '/admin/servers/:slug', element: <ServerPage /> },
      { path: '/admin/servers', element: <h1>The list</h1> },
    ],
    { route: `/admin/servers/gitea${search}` },
  );
  const refresh = () => app.queryClient.invalidateQueries({ queryKey: queryKeys.servers });
  return { ...app, gateway, sent, refresh };
}
type App = ReturnType<typeof mount>;

/** Answers the next edits of the server in turn; then the gateway does. */
const answerPut = (...answers: (() => Response)[]) => {
  const left = [...answers];
  server.use(http.put(PATH, () => left.shift()?.()));
};

const save = (name = 'Save access') => screen.findByRole('button', { name, hidden: true });
const isOff = (button: HTMLElement) =>
  button.getAttribute('aria-disabled') === 'true' || button.hasAttribute('disabled');
const pressSave = async ({ user }: App) => user.click(await save());
const chip = (group: string) => screen.queryByRole('button', { name: `Remove group ${group}` });
async function add({ user }: App, group: string) {
  await user.type(await screen.findByRole('combobox', { name: 'Groups' }), `${group}{Enter}`);
  await waitFor(() => expect(chip(group)).toBeTruthy());
}
const bar = async () => {
  const alert = (await screen.findByText(SOMEONE)).closest<HTMLElement>('[role="alert"]');
  return within(alert!);
};
const tab = (name: RegExp | string) =>
  within(screen.getByRole('navigation', { name: 'Parts of the server' })).getByRole('link', {
    name,
  });

const groupsField = () => screen.findByRole('combobox', { name: 'Groups' });

describe('the access of a server', () => {
  it('is shown as it is saved, with nothing to save', async () => {
    mount({ view: { access: { kind: 'groups', groups: ['dev'], users: [ANNA] } } });
    const region = within(await screen.findByRole('region', { name: 'Who can use Gitea' }));
    expect(
      region
        .getByRole('radio', { name: 'Only some groups and people' })
        .getAttribute('aria-checked'),
    ).toBe('true');
    expect(chip('dev')).toBeTruthy();
    expect(await screen.findByRole('button', { name: 'Remove Anna' })).toBeTruthy();
    expect(isOff(await save())).toBe(true);
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(region.getByText('Administrators can use every server that is turned on.')).toBeTruthy();
    // The settings are another tab.
    expect(screen.queryByRole('textbox', { name: 'Name' })).toBeNull();
  });

  it('is sent with the settings and the version of the latest answer, version 0 too', async () => {
    const app = mount({
      view: { access: open('dev'), newTools: 'hide', dailyLimit: 5, timeoutMs: 9000 },
    });
    await add(app, 'ops');
    app.gateway.view = { ...app.gateway.view, name: 'Gitea two', version: 0 };
    await app.refresh();
    await screen.findByRole('heading', { level: 1, name: /Gitea two/ });
    await pressSave(app);
    expect(await screen.findByText('Access saved')).toBeTruthy();
    const { name, description, url, auth, timeoutMs, dailyLimit, newTools } = app.gateway.view;
    expect(app.sent).toEqual([
      {
        name,
        description,
        url,
        auth,
        timeoutMs,
        dailyLimit,
        newTools,
        access: open('dev', 'ops'),
        version: 0,
      },
    ]);
    expect(name).toBe('Gitea two');
    await waitFor(async () => expect(isOff(await save())).toBe(true));
    expect(screen.queryByText(SOMEONE)).toBeNull();
  });

  it('is sent without a version to a gateway that tells none', async () => {
    const app = mount({ view: { access: open('dev'), version: undefined } });
    await add(app, 'ops');
    await pressSave(app);
    await screen.findByText('Access saved');
    expect(app.sent[0]).not.toHaveProperty('version');
  });

  it('a group that is still typed is saved too, and shown as saved', async () => {
    const app = mount({ view: { access: open('dev') } });
    await app.user.type(await screen.findByRole('combobox', { name: 'Groups' }), 'release');
    await pressSave(app);
    await screen.findByText('Access saved');
    expect(app.sent[0]?.access).toEqual(open('dev', 'release'));
    await waitFor(() => expect(chip('release')).toBeTruthy());
    expect(screen.queryByText(SOMEONE)).toBeNull();
  });

  it('"Undo" goes back to what is saved, and keeps the focus on the page', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    await app.user.keyboard('{Escape}');
    await app.user.click(await screen.findByRole('button', { name: 'Undo' }));
    expect(chip('ops')).toBeNull();
    expect(chip('dev')).toBeTruthy();
    expect(document.activeElement).not.toBe(document.body);
    expect(app.sent).toEqual([]);
  });

  it('nobody at all is refused before sending, and the field takes the focus', async () => {
    const app = mount();
    await app.user.click(await screen.findByRole('radio', { name: 'Only some groups and people' }));
    await pressSave(app);
    expect(await screen.findByText('List at least one group or person')).toBeTruthy();
    const groups = screen.getByRole('combobox', { name: 'Groups' });
    expect(groups.getAttribute('aria-invalid')).toBe('true');
    await waitFor(() => expect(document.activeElement).toBe(groups));
    expect(app.sent).toEqual([]);
  });

  it('an unknown person is told under People, and what is chosen stays', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    answerPut(() => errorResponse(422, 'invalid_access', `unknown user ${ANNA}`));
    await pressSave(app);
    const people = await screen.findByRole('combobox', { name: 'People', hidden: true });
    await waitFor(() => expect(people.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText(`unknown user ${ANNA}`)).toBeTruthy();
    expect(chip('ops')).toBeTruthy();
    expect(isOff(await save())).toBe(false);
  });

  it('another refusal is told over the button', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    answerPut(() => errorResponse(500, 'internal'));
    await pressSave(app);
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('The access was not saved');
    expect(alert.textContent).toContain('500');
    expect(chip('ops')).toBeTruthy();
  });

  it('a group that nobody is in yet is told only after an answer about the groups, and may be saved', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'develpers');
    expect(
      await screen.findByText('The gateway knows nobody in “develpers” yet. Check the spelling.'),
    ).toBeTruthy();
    await pressSave(app);
    await screen.findByText('Access saved');
  });

  it('an answer about the groups that is out of date tells of no unknown group any more', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'develpers');
    await screen.findByText(/knows nobody/);
    server.use(http.get('/api/groups/known', () => errorResponse(500, 'internal')));
    await app.queryClient.invalidateQueries({ queryKey: queryKeys.knownGroups });
    await waitFor(() => expect(screen.queryByText(/knows nobody/)).toBeNull());
    expect(chip('develpers')).toBeTruthy();
  });

  it('a refused field takes the focus when it is refused, not at a return to the tab', async () => {
    const app = mount();
    await app.user.click(await screen.findByRole('radio', { name: 'Only some groups and people' }));
    await pressSave(app);
    await waitFor(async () => expect(document.activeElement).toBe(await groupsField()));
    await app.user.click(tab('Settings'));
    await screen.findByRole('textbox', { name: 'Name' });
    await app.user.click(tab(/^Access/));
    expect((await groupsField()).getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).not.toBe(await groupsField());
    await pressSave(app);
    await waitFor(async () => expect(document.activeElement).toBe(await groupsField()));
  });

  it('says nothing of an unknown group without an answer about the groups', async () => {
    const app = mount({ view: { access: open('dev') } });
    let asked = false;
    server.use(
      http.get('/api/groups/known', () => {
        asked = true;
        return errorResponse(500, 'internal');
      }),
    );
    await add(app, 'develpers');
    await waitFor(() => expect(asked).toBe(true));
    await waitFor(() =>
      expect(app.queryClient.getQueryState(queryKeys.knownGroups)?.status).toBe('error'),
    );
    expect(screen.queryByText(/knows nobody/)).toBeNull();
  });
});

/** Somebody else opened the server to `group`, and the save of this page was told so. */
async function told(group = 'analytics') {
  const app = mount({ view: { access: open('dev') } });
  await add(app, 'ops');
  app.gateway.change({ access: open(group) });
  await pressSave(app);
  return { app, theirs: await bar() };
}
const overButton = (theirs: Awaited<ReturnType<typeof bar>>) =>
  theirs.getByRole('button', { name: 'Save over it', hidden: true });

describe('the access and the changes of others', () => {
  it('turning the server on while something is chosen is nobody else’s change', async () => {
    const app = mount({ view: { access: open('dev'), status: 'disabled' } });
    await add(app, 'ops');
    await app.user.click(await screen.findByRole('button', { name: 'Turn on', hidden: true }));
    await screen.findByRole('button', { name: 'Update tools', hidden: true });
    expect(screen.queryByText(SOMEONE)).toBeNull();
    expect(chip('ops')).toBeTruthy();
    await pressSave(app);
    await screen.findByText('Access saved');
    expect(app.sent).toMatchObject([{ version: 1, access: open('dev', 'ops') }]);
  });

  it('a newer version with the same access is saved over at the second try, with its settings', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    app.gateway.change({ description: 'Changed meanwhile' });
    await pressSave(app);
    await screen.findByText('Access saved');
    expect(app.sent.map(({ version }) => version)).toEqual([0, 1]);
    expect(app.sent[1]?.description).toBe('Changed meanwhile');
    expect(screen.queryByText(SOMEONE)).toBeNull();
  });

  it('an access changed by another is told, not written over, and "Save over it" saves', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    app.gateway.change({
      access: { kind: 'groups', groups: ['analytics'], users: [ANNA] },
      description: 'Theirs',
    });
    await pressSave(app);
    const theirs = await bar();
    expect(theirs.getByText(/Now it is open to/).textContent).toContain('analytics, Anna');
    expect(app.gateway.view.access).toMatchObject({ groups: ['analytics'] });
    expect(chip('ops')).toBeTruthy();
    expect(isOff(await save())).toBe(true);
    await pressSave(app);
    expect(app.sent).toHaveLength(1);

    await app.user.click(theirs.getByRole('button', { name: 'Save over it', hidden: true }));
    await screen.findByText('Access saved');
    expect(app.sent[1]).toMatchObject({
      version: 1,
      access: open('dev', 'ops'),
      description: 'Theirs',
    });
    await waitFor(() => expect(screen.queryByText(SOMEONE)).toBeNull());
    expect(document.activeElement).not.toBe(document.body);
  });

  it('"Drop my changes" takes the access of the other, without a request', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    app.gateway.change({ access: { kind: 'all' } });
    await app.refresh();
    const theirs = await bar();
    expect(theirs.getByText(/Now it is open to/).textContent).toContain('everyone');
    await app.user.click(theirs.getByRole('button', { name: 'Drop my changes', hidden: true }));
    await waitFor(() => expect(screen.queryByText(SOMEONE)).toBeNull());
    expect(
      screen
        .getByRole('radio', { name: 'Everyone who can sign in', hidden: true })
        .getAttribute('aria-checked'),
    ).toBe('true');
    expect(isOff(await save())).toBe(true);
    expect(app.sent).toEqual([]);
    expect(document.activeElement).not.toBe(document.body);
  });

  it('"Save over it" with nobody chosen says so under the field, and the bar stays', async () => {
    const { app, theirs } = await told();
    await app.user.click(screen.getByRole('button', { name: 'Remove group ops', hidden: true }));
    await app.user.click(screen.getByRole('button', { name: 'Remove group dev', hidden: true }));
    await app.user.click(overButton(theirs));
    expect(await screen.findByText('List at least one group or person')).toBeTruthy();
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByRole('combobox', { name: 'Groups', hidden: true }),
      ),
    );
    expect(screen.getByText(SOMEONE)).toBeTruthy();
    expect(app.sent).toHaveLength(1);
  });

  it('"Save over it" that is refused leaves the reason, and the next save goes over theirs', async () => {
    const { app, theirs } = await told();
    server.use(
      http.put(PATH, () => errorResponse(422, 'invalid_access', `unknown user ${ANNA}`), {
        once: true,
      }),
    );
    await app.user.click(overButton(theirs));
    expect(await screen.findByText(`unknown user ${ANNA}`)).toBeTruthy();
    expect(screen.queryByText(SOMEONE)).toBeNull();
    await pressSave(app);
    await screen.findByText('Access saved');
    expect(app.sent.at(-1)).toMatchObject({ version: 1, access: open('dev', 'ops') });
  });

  it('"Save over it" after one more change tells of that one', async () => {
    const { app, theirs } = await told();
    app.gateway.change({ access: open('finance') });
    await app.user.click(overButton(theirs));
    await screen.findByText(/Now it is open to finance/);
    expect(app.gateway.view.access).toEqual(open('finance'));
    await app.user.click(overButton(await bar()));
    await screen.findByText('Access saved');
    expect(app.gateway.view.access).toEqual(open('dev', 'ops'));
  });

  it('what was refused is not ours when somebody else saves the same', async () => {
    const { app } = await told();
    await add(app, 'qa');
    app.gateway.change({ access: open('dev', 'ops') });
    await app.refresh();
    expect(await screen.findByText(/Now it is open to dev, ops/)).toBeTruthy();
    expect(isOff(await save())).toBe(true);
  });

  it('nor when the server could not be read after the refusal', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    server.use(http.get(PATH, () => errorResponse(500, 'internal')));
    server.use(http.put(PATH, () => errorResponse(409, 'server_conflict'), { once: true }));
    await pressSave(app);
    await screen.findByText('The access was not saved');
    await add(app, 'qa');
    app.gateway.change({ access: open('dev', 'ops') });
    server.use(http.get(PATH, () => HttpResponse.json(app.gateway.view)));
    await app.refresh();
    expect(await screen.findByText(SOMEONE)).toBeTruthy();
  });

  it.each([0, undefined])(
    'refusals that no new version explains (%s) end in the bar, and "Save over it" works',
    async (version) => {
      const app = mount({ view: { access: open('dev'), version } });
      await add(app, 'ops');
      let puts = 0;
      server.use(
        http.put(PATH, async ({ request }) => {
          puts += 1;
          return puts < 3
            ? errorResponse(409, 'server_conflict')
            : app.gateway.save(UpdateServerRequest.parse(await request.json()));
        }),
      );
      await pressSave(app);
      await app.user.click(overButton(await bar()));
      await screen.findByText('Access saved');
      await waitFor(() => expect(screen.queryByText(SOMEONE)).toBeNull());
      expect(puts).toBe(3);
    },
  );

  it('"Save over it" takes the bar away also when no new version came and the save is refused', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    let puts = 0;
    server.use(
      http.put(PATH, () => {
        puts += 1;
        return puts < 3 ? errorResponse(409, 'server_conflict') : errorResponse(422, 'invalid_x');
      }),
    );
    await pressSave(app);
    await app.user.click(overButton(await bar()));
    expect(await screen.findByText('The access was not saved')).toBeTruthy();
    expect(screen.queryByText(SOMEONE)).toBeNull();
    expect(isOff(await save())).toBe(false);
  });

  it('a second refusal in a row ends in the bar, not in a circle', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    let puts = 0;
    server.use(
      http.put(PATH, () => {
        puts += 1;
        app.gateway.change({ description: `Change ${puts}` });
        return errorResponse(409, 'server_conflict');
      }),
    );
    await pressSave(app);
    await bar();
    expect(puts).toBe(2);
    expect(isOff(await save())).toBe(true);
    // It is still there after one more answer.
    await app.refresh();
    expect(screen.getByText(SOMEONE)).toBeTruthy();
    expect(puts).toBe(2);
  });

  it('a refusal after which the server cannot be read keeps what is chosen', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    server.use(http.get(PATH, () => errorResponse(500, 'internal')));
    answerPut(() => errorResponse(409, 'server_conflict'));
    await pressSave(app);
    expect(await screen.findByText('The access was not saved')).toBeTruthy();
    expect(
      screen.getByText(/changed meanwhile, and its new state could not be loaded/),
    ).toBeTruthy();
    expect(chip('ops')).toBeTruthy();
  });

  it('what is chosen while the access is saved stays, and is nobody else’s change', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    let puts = 0;
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(PATH, async ({ request }) => {
        puts += 1;
        const body = UpdateServerRequest.parse(await request.json());
        await held;
        return app.gateway.save(body);
      }),
    );
    await pressSave(app);
    const again = await save('Saving…');
    await app.user.click(again);
    // As Enter in a field does.
    fireEvent.submit(again);
    await add(app, 'qa');
    release();
    await screen.findByText('Access saved');
    expect(puts).toBe(1);
    await waitFor(async () => expect(isOff(await save())).toBe(false));
    expect(screen.queryByText(SOMEONE)).toBeNull();
    expect(chip('qa')).toBeTruthy();
    expect(app.gateway.view.access).toEqual(open('dev', 'ops'));
  });
});

const lose = (app: App, stored: boolean, respond = () => HttpResponse.error() as Response) =>
  server.use(
    http.put(PATH, async ({ request }) => {
      if (stored) app.gateway.save(UpdateServerRequest.parse(await request.json()));
      return respond();
    }),
  );

describe('an edit whose answer was lost', () => {
  it('is saved when the server has it', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    lose(app, true);
    await pressSave(app);
    expect(await screen.findByText('Access saved')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText(SOMEONE)).toBeNull();
  });

  it('is not said to have failed when the server does not have it', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    lose(app, false);
    await pressSave(app);
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('The gateway did not confirm the change');
    expect(alert.textContent).toContain('still had the earlier access');
    expect(screen.queryByText('The access was not saved')).toBeNull();
    expect(chip('ops')).toBeTruthy();
    expect(isOff(await save())).toBe(false);
  });

  it.each([
    ['no answer', () => HttpResponse.error()],
    ['a failure of the server', () => errorResponse(500, 'internal')],
    ['an answer that is not understood', () => HttpResponse.json({ ok: true })],
  ])('after %s is not known when the server cannot be read, until it can', async (_, respond) => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    lose(app, true, respond);
    server.use(http.get(PATH, () => HttpResponse.error()));
    await pressSave(app);
    expect(await screen.findByText(/may or may not be saved/)).toBeTruthy();
    expect(screen.getByText('The gateway did not confirm the change')).toBeTruthy();
    expect(screen.queryByText('The access was not saved')).toBeNull();
    expect(chip('ops')).toBeTruthy();
    await add(app, 'qa');
    server.use(http.get(PATH, () => HttpResponse.json(app.gateway.view)));
    await app.refresh();
    await waitFor(() => expect(screen.queryByText('This page may be out of date')).toBeNull());
    expect(screen.queryByText(SOMEONE)).toBeNull();
    expect(chip('qa')).toBeTruthy();
  });
});

describe('what is not saved yet', () => {
  it('outlives a look at the tools; its tab says so, to screen readers too', async () => {
    const app = mount({ view: { access: open('dev') }, tools: [adminTool('create_issue')] });
    await add(app, 'ops');
    expect(tab('Access, unsaved changes')).toBeTruthy();
    await app.user.click(tab(/^Tools/));
    await screen.findByText('create_issue');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    await app.user.click(tab('Access, unsaved changes'));
    await waitFor(() => expect(chip('ops')).toBeTruthy());
    await pressSave(app);
    await waitFor(() => expect(tab('Access')).toBeTruthy());
  });

  it('is asked about before the page is left', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    await app.user.click(screen.getByRole('link', { name: 'Servers', hidden: true }));
    const question = await screen.findByRole('alertdialog', { name: 'Leave without saving?' });
    await app.user.click(within(question).getByRole('button', { name: 'Leave' }));
    expect(await screen.findByText('The list')).toBeTruthy();
  });

  it('a page without changes is left without a question', async () => {
    const { user } = mount();
    await save();
    await user.click(screen.getByRole('link', { name: 'Servers' }));
    expect(await screen.findByText('The list')).toBeTruthy();
  });

  it('is not sent with the settings, which take the latest access', async () => {
    const app = mount({ view: { access: open('dev') } });
    await add(app, 'ops');
    await app.user.click(tab('Settings'));
    const name = await screen.findByRole('textbox', { name: 'Name' });
    await app.user.type(name, ' two');
    app.gateway.change({ access: open('analytics') });
    await app.user.click(await screen.findByRole('button', { name: 'Save' }));
    await screen.findByText('Server saved');
    expect(app.sent.at(-1)).toMatchObject({
      name: 'Gitea two',
      access: open('analytics'),
      version: 1,
    });
    // And the access still tells of the other's change.
    await app.user.click(tab(/^Access/));
    await bar();
  });
});

const own = (name: string) => adminTool(name, { access: { kind: 'groups', groups: ['dev'] } });

describe('tools narrower than the server', () => {
  it('are counted, with a link to them', async () => {
    const app = mount({ tools: [own('a'), own('b'), adminTool('c')] });
    const region = await screen.findByRole('region', { name: '2 tools have their own access' });
    await app.user.click(within(region).getByRole('link', { name: 'Show them' }));
    expect(await screen.findByText('a')).toBeTruthy();
    expect(screen.queryByText('c')).toBeNull();
    expect(app.router.state.location.search).toBe('?rule=own');
  });

  it('are not counted from an answer that is out of date, and not named when there are none', async () => {
    const app = mount({ tools: [own('a')] });
    await screen.findByRole('region', { name: '1 tool has its own access' });
    server.use(http.get(`${PATH}/tools`, () => errorResponse(500, 'internal')));
    await app.refresh();
    await screen.findByText('This page may be out of date');
    expect(screen.queryByRole('region', { name: /own access/ })).toBeNull();
  });
});

const region = () => screen.findByRole('region', { name: 'Check one person' });

describe('"Check one person"', () => {
  type Row = PersonServers[number];
  const row = (over: Partial<Row> = {}): Row => ({
    slug: 'gitea',
    name: 'Gitea',
    status: 'active',
    access: open('dev'),
    allowed: true,
    reasons: [{ kind: 'group', group: 'dev' }],
    tools: 4,
    toolCount: 5,
    ...over,
  });
  const denied = (over: Partial<Row> = {}) =>
    row({ allowed: false, reasons: [], tools: 0, ...over });
  const answer = (...rows: Row[]) =>
    server.use(http.get(`/api/users/${ANNA}/servers`, () => HttpResponse.json(rows)));
  function check(rows: Row[], person: Parameters<typeof userSummary>[0] = {}) {
    const app = mount({ view: { access: open('dev') }, search: `?tab=access&user=${ANNA}` });
    answer(...rows);
    server.use(
      http.get('/api/users', () => HttpResponse.json([userSummary({ id: ANNA, ...person })])),
    );
    return app;
  }
  it('asks about the person who is chosen', async () => {
    const app = mount({ view: { access: open('dev') } });
    answer(row());
    const part = within(await region());
    expect(part.getByText(/The gateway says whether the server is open to them/)).toBeTruthy();
    await app.user.click(part.getByRole('combobox'));
    await app.user.click(await screen.findByRole('option', { name: /Anna/ }));
    expect(await part.findByText('Can use it')).toBeTruthy();
    expect(part.getByText('Through group dev')).toBeTruthy();
    expect(part.getByText('4 of the 5 tools that agents see')).toBeTruthy();
    expect(part.getByRole('link', { name: 'Open Anna' }).getAttribute('href')).toBe(
      `/admin/users/${ANNA}`,
    );
  });

  it.each<[string, Row, Parameters<typeof userSummary>[0], string[]]>([
    [
      'an administrator',
      row({ reasons: [{ kind: 'admin' }], tools: 5 }),
      { role: 'admin' },
      ['Can use it', 'Open to administrators', 'All 5 tools that agents see'],
    ],
    ['one who is named', row({ reasons: [{ kind: 'named' }] }), {}, ['Named in its access']],
    ['one who is not let in', denied(), {}, ['Cannot use it', 'Not in dev']],
    [
      'a server that is off',
      denied({ status: 'disabled', reasons: [{ kind: 'admin' }] }),
      { role: 'admin' },
      ['Cannot use it', 'The server is turned off'],
    ],
    [
      'a managed person who is named',
      denied({ access: { kind: 'groups', groups: [], users: [ANNA] } }),
      { directoryManaged: true },
      ['Cannot use it', 'Only groups from the identity provider count for this person'],
    ],
    [
      'a person whose account is off',
      row(),
      { disabled: true },
      [
        'Cannot use it',
        'The gateway lets this account in nowhere now',
        'With access back: can use it',
      ],
    ],
    [
      'a service account that is off',
      denied(),
      { kind: 'service', disabled: true },
      ['Cannot use it', 'Once turned on: cannot use it', 'Not in dev'],
    ],
    [
      'a server whose tools are all hidden',
      row({ tools: 0, toolCount: 0 }),
      {},
      ['Can use it', 'Agents see no tools of it.'],
    ],
  ])('answers about %s', async (_, rows, person, texts) => {
    check([rows], person);
    const part = within(await region());
    await part.findByText(texts[0]!);
    for (const text of texts) expect(part.getByText(new RegExp(text))).toBeTruthy();
  });

  it('leads to the page of a service account', async () => {
    check([row()], { kind: 'service' });
    const link = await within(await region()).findByRole('link', { name: 'Open Anna' });
    expect(link.getAttribute('href')).toBe(`/admin/service-accounts/${ANNA}`);
  });

  it('says so when the answer has nothing about this server', async () => {
    check([row({ slug: 'other' })]);
    const part = within(await region());
    expect(await part.findByText('The gateway said nothing about this server')).toBeTruthy();
    expect(part.queryByText(/Cannot use it/)).toBeNull();
  });

  it('an answer that failed denies nothing and is asked for again', async () => {
    const app = check([denied()]);
    const url = `/api/users/${ANNA}/servers`;
    server.use(http.get(url, () => errorResponse(500, 'internal')));
    const part = within(await region());
    expect(await part.findByText('The answer about Anna could not be loaded')).toBeTruthy();
    expect(part.queryByText(/Can(not)? use it/)).toBeNull();
    answer(denied());
    await app.user.click(part.getByRole('button', { name: 'Try again' }));
    expect(await part.findByText('Cannot use it')).toBeTruthy();
    // One more failure: the earlier answer denies nothing any more.
    server.use(http.get(url, () => errorResponse(500, 'internal')));
    await app.queryClient.invalidateQueries({ queryKey: queryKeys.userServers(ANNA) });
    expect(await part.findByText('The answer about Anna may be out of date')).toBeTruthy();
    expect(part.queryByText('Cannot use it')).toBeNull();
    expect(part.getByText('Not known')).toBeTruthy();
  });

  it('answers by the saved access, and anew after it is saved', async () => {
    const app = check([denied()]);
    const part = within(await region());
    await part.findByText('Cannot use it');
    expect(part.queryByText(/By the saved access/)).toBeNull();
    await add(app, 'ops');
    expect(part.getByText('By the saved access, not by your changes here.')).toBeTruthy();
    answer(row({ reasons: [{ kind: 'group', group: 'ops' }] }));
    await pressSave(app);
    expect(await part.findByText('Through group ops')).toBeTruthy();
    expect(part.queryByText('Cannot use it')).toBeNull();
    expect(part.queryByText(/By the saved access/)).toBeNull();
  });

  it('the answer about the access before is not shown while the new one is asked about', async () => {
    const app = check([denied()]);
    const part = within(await region());
    await part.findByText('Cannot use it');
    await add(app, 'ops');
    server.use(http.get(`/api/users/${ANNA}/servers`, () => delay('infinite')));
    await pressSave(app);
    await screen.findByText('Access saved');
    await waitFor(() => expect(part.getByText('Loading…')).toBeTruthy());
    expect(part.queryByText('Cannot use it')).toBeNull();
  });
});
