import { AccessInput, type AdminTool, type ServerView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, onTestFinished } from 'vite-plus/test';
import { z } from 'zod';
import { queryKeys } from '@/api/queries.ts';
import { adminTool, serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { ServerPage } from './ServerPage.tsx';

const dev = { kind: 'groups' as const, groups: ['dev'] };
const TOOLS = [
  adminTool('issue_create', { annotations: { destructiveHint: true } }),
  adminTool('issue_list', { annotations: { readOnlyHint: true } }),
  adminTool('repo_drop', {
    access: { ...dev, users: ['11111111-1111-4111-8111-111111111111'] },
  }),
  adminTool('repo_secret', { hidden: true }),
];
const many = (n: number) =>
  Array.from({ length: n }, (_, i) => adminTool(`tool_${String(i + 1).padStart(3, '0')}`));
const checks = {
  high: 1,
  warnings: 0,
  findings: [
    {
      rule: 'bidi-control',
      severity: 'high' as const,
      path: 'description',
      line: null,
      description: 'an override (U+202E)',
    },
  ],
};

const ToolsChange = z.looseObject({
  tools: z.array(z.string()),
  hidden: z.boolean().optional(),
  access: AccessInput.nullish(),
});

interface Sent {
  route: string;
  tools: string[];
  rest: unknown;
}

/** A server of the API that keeps what is changed; `refuse` answers for the change it is given. */
function mount(
  tools: AdminTool[] = TOOLS,
  {
    view = {},
    search = '',
    refuse = () => undefined,
  }: {
    view?: Partial<ServerView>;
    search?: string;
    refuse?: (n: number) => Response | undefined | Promise<Response>;
  } = {},
) {
  const sent: Sent[] = [];
  const state = { tools, asked: 0 };
  server.use(
    http.get('/api/groups/known', () => HttpResponse.json(['dev', 'ops'])),
    http.get('/api/servers/gitea', () =>
      HttpResponse.json(
        serverView({ lastSyncAt: '2026-12-24T10:00:00Z', toolCount: tools.length, ...view }),
      ),
    ),
    http.get('/api/servers/gitea/tools', () => {
      state.asked += 1;
      return HttpResponse.json(state.tools);
    }),
    http.put('/api/servers/gitea/tools/:route', async ({ request, params }) => {
      const body = ToolsChange.parse(await request.json());
      const { tools: names, ...rest } = body;
      sent.push({ route: String(params['route']), tools: names, rest });
      const refusal = await refuse(sent.length);
      if (refusal) return refusal;
      const { hidden, access } = body;
      if (access !== undefined) {
        state.tools = state.tools.map((tool) =>
          names.includes(tool.name) ? { ...tool, access: access ?? undefined } : tool,
        );
      }
      if (hidden !== undefined) {
        state.tools = state.tools.map((tool) =>
          names.includes(tool.name) ? { ...tool, hidden } : tool,
        );
      }
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const app = renderWithApp(<ServerPage />, {
    route: `/admin/servers/gitea${search}`,
    path: '/admin/servers/:slug',
  });
  return { ...app, sent, state };
}

const ticks = () => screen.queryAllByRole('checkbox', { name: /^Select (?!all$|this page$)/ });
const shown = () => ticks().map((c) => c.getAttribute('aria-label')!.slice('Select '.length));
const loaded = () => screen.findByRole('table');
const row = (name: string) => within(screen.getByText(name).closest('tr')!);
const button = (name: string) => screen.getByRole('button', { name });
const isOff = (name: string) => button(name).getAttribute('aria-disabled') === 'true';
const tick = (name: string) => screen.getByRole('checkbox', { name });
const pick = (name: string) => tick(`Select ${name}`);

const openFor = async (user: ReturnType<typeof mount>['user'], n: string) => {
  await user.click(button('Who can use them'));
  return within(await screen.findByRole('dialog', { name: `Who can use ${n}` }));
};

describe('the list', () => {
  it('finds tools by text and keeps the search in the address', async () => {
    const { user, router } = mount();
    await loaded();
    await user.type(screen.getByRole('searchbox', { name: 'Find a tool' }), 'ISSUE');
    await waitFor(() => expect(shown()).toEqual(['issue_create', 'issue_list']));
    await waitFor(() => expect(router.state.location.search).toBe('?q=ISSUE'));
    await user.type(screen.getByRole('searchbox'), 'zzz');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    await user.click(button('Clear filters'));
    await waitFor(() => expect(shown()).toHaveLength(4));
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it.each([
    ['Who can use it', 'Its own access', '?rule=own', ['repo_drop']],
    ['Agents', 'Hidden', '?seen=hidden', ['repo_secret']],
    ['What it does', 'Only reads', '?effect=reads', ['issue_list']],
    ['What it does', 'Can delete data', '?effect=deletes', ['issue_create']],
    ['What it does', 'Not said', '?effect=unsaid', ['repo_drop', 'repo_secret']],
  ])('filter "%s": "%s"', async (filter, option, search, names) => {
    const { user, router } = mount();
    await loaded();
    await user.click(screen.getByRole('combobox', { name: filter }));
    await user.click(await screen.findByRole('option', { name: option }));
    await waitFor(() => expect(shown()).toEqual(names));
    expect(router.state.location.search).toBe(search);
  });

  it('opens with the search, the filter and the page of the address', async () => {
    mount(many(45), { search: '?seen=seen&q=tool&page=3' });
    await loaded();
    expect(shown()).toEqual(['tool_041', 'tool_042', 'tool_043', 'tool_044', 'tool_045']);
    expect(screen.getByText('41–45 of 45')).toBeTruthy();
  });

  it('shows the rule of a tool and what its server says about it', async () => {
    mount();
    await loaded();
    expect(row('repo_drop').getByText('dev, 1 person')).toBeTruthy();
    expect(row('repo_drop').getByText('Not said')).toBeTruthy();
    expect(row('issue_list').getByText('Same as the server')).toBeTruthy();
    expect(row('issue_list').getByText('Only reads')).toBeTruthy();
    expect(row('issue_create').getByText('Can delete data')).toBeTruthy();
    expect(screen.getByText(/The gateway does not check that/)).toBeTruthy();
  });

  it('shows what the content checks found in a tool, hidden characters as code points', async () => {
    const { user } = mount([
      adminTool('create_issue'),
      adminTool('evil', { description: 'Does\u202E evil', checks }),
    ]);
    await loaded();
    expect(row('evil').getByText('bidi-control')).toBeTruthy();
    expect(row('evil').getByText('U+202E')).toBeTruthy();
    expect(row('create_issue').queryByText('High')).toBeNull();
    expect(screen.getByText('The content checks found something in 1 tool')).toBeTruthy();
    await user.click(screen.getByRole('link', { name: 'Show it' }));
    await waitFor(() => expect(shown()).toEqual(['evil']));
    expect(screen.queryByText(/content checks found/)).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('hidden characters of a finding are shown as code points', async () => {
    const findings = [{ ...checks.findings[0]!, description: 'says go\u200B on' }];
    mount([adminTool('evil', { checks: { ...checks, findings } })]);
    await loaded();
    expect(row('evil').getByText('U+200B')).toBeTruthy();
  });

  it('a page past the end is the last one', async () => {
    mount(many(45), { search: '?page=9' });
    await loaded();
    expect(shown()).toHaveLength(5);
    expect(screen.getByText('41–45 of 45')).toBeTruthy();
  });

  it('of a server that is off it does not say what agents see', async () => {
    const off = { status: 'disabled' as const };
    const evil = adminTool('evil', { checks, hidden: true, access: dev });
    mount([evil], { view: off });
    await loaded();
    expect(screen.getByText('The content checks found something in 1 tool')).toBeTruthy();
    expect(screen.getByText('Read the findings and hide a tool you do not trust.')).toBeTruthy();
    expect(screen.getByText('Some tools have their own access')).toBeTruthy();
    expect(screen.queryByText('Agents see none of these tools')).toBeNull();
    expect(screen.queryByText(/Agents still see/)).toBeNull();
  });

  it('says nothing about the content checks when they found nothing', async () => {
    mount();
    await loaded();
    expect(screen.queryByText(/content checks/i)).toBeNull();
  });

  it('advises to hide new tools while a rule can be lost with a renamed tool', async () => {
    const advice = 'Some tools have their own access';
    const { unmount } = mount();
    await loaded();
    expect(screen.getByText(advice)).toBeTruthy();
    expect(
      screen.getByRole('link', { name: 'Hide new tools until I check them' }).getAttribute('href'),
    ).toBe('/admin/servers/gitea?tab=settings');
    unmount();
    const hiding = mount(TOOLS, { view: { newTools: 'hide' } });
    await loaded();
    expect(screen.queryByText(advice)).toBeNull();
    hiding.unmount();
    mount([adminTool('a')]);
    await loaded();
    expect(screen.queryByText(advice)).toBeNull();
  });
});

describe('why there is nothing', () => {
  const sign = { kind: 'pat_user' as const, header: 'A', template: '{secret}' };
  it.each<[string, Partial<ServerView>, string, RegExp]>([
    ['never updated', { lastSyncAt: null }, 'No tools yet', /after a successful update/],
    [
      'needs a sign-in',
      { auth: sign, lastSyncError: 'An administrator needs to connect this server' },
      'No tools yet',
      /after you sign in/,
    ],
    [
      'needed a sign-in before its kind was changed',
      { lastSyncError: 'An administrator needs to connect this server' },
      'No tools yet',
      /after a successful update/,
    ],
    ['updated, none listed', {}, 'This server has no tools', /last update worked and brought none/],
    [
      'the last one failed, the one before brought none',
      { lastSyncError: 'Could not reach the upstream', protocolVersion: '2026-07-28' },
      'This server has no tools',
      /last successful update brought none/,
    ],
  ])('%s', async (_, view, title, why) => {
    mount([], { view: { toolCount: 0, ...view } });
    expect(await screen.findByText(title)).toBeTruthy();
    expect(screen.getByText(why)).toBeTruthy();
  });

  it('all hidden', async () => {
    const hidden = [adminTool('a', { hidden: true }), adminTool('b', { hidden: true })];
    const { unmount } = mount(hidden);
    expect(await screen.findByText('Agents see none of these tools')).toBeTruthy();
    unmount();
    mount([...hidden, adminTool('c')]);
    await loaded();
    expect(screen.queryByText('Agents see none of these tools')).toBeNull();
  });

  it('an earlier answer denies nothing', async () => {
    const { queryClient } = mount([]);
    await screen.findByText('This server has no tools');
    server.use(http.get('/api/servers/gitea/tools', () => errorResponse(500, 'internal')));
    void queryClient.invalidateQueries({ queryKey: queryKeys.tools('gitea') });
    expect(await screen.findByText('The earlier list was empty')).toBeTruthy();
    expect(screen.queryByText('This server has no tools')).toBeNull();
  });
});

describe('the selection', () => {
  it('hides the tools found with one request, and none that are not shown', async () => {
    const { user, sent } = mount();
    await loaded();
    expect(isOff('Hide')).toBe(true);
    await user.click(pick('repo_drop'));
    expect(screen.getByText('1 selected')).toBeTruthy();
    await user.type(screen.getByRole('searchbox'), 'issue');
    await waitFor(() => expect(shown()).toHaveLength(2));
    expect(screen.queryByText(/selected$/)).toBeNull();
    await user.click(tick('Select all'));
    expect(screen.getByText('2 selected')).toBeTruthy();
    await user.click(button('Hide'));
    await waitFor(() =>
      expect(sent).toEqual([
        { route: 'hidden', tools: ['issue_create', 'issue_list'], rest: { hidden: true } },
      ]),
    );
    expect(await screen.findByText('Tool visibility updated')).toBeTruthy();
    await waitFor(() => expect(isOff('Show')).toBe(false));
    await user.click(button('Show'));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.rest).toEqual({ hidden: false });
  });

  it('what a filter took out is not selected when it is back', async () => {
    const { user } = mount();
    await loaded();
    await user.click(pick('repo_drop'));
    await user.click(pick('issue_list'));
    await user.type(screen.getByRole('searchbox'), 'issue');
    expect(await screen.findByText('1 selected')).toBeTruthy();
    await user.clear(screen.getByRole('searchbox'));
    await waitFor(() => expect(shown()).toHaveLength(4));
    expect(screen.getByText('1 selected')).toBeTruthy();
    expect(pick('repo_drop').getAttribute('aria-checked')).toBe('false');
  });

  it('takes the page first, and all that is found with a second press', async () => {
    const { user, sent } = mount(many(45));
    await loaded();
    await user.click(tick('Select this page'));
    expect(screen.getByText('20 selected')).toBeTruthy();
    await user.click(button('Select all 45 found'));
    expect(screen.getByText('45 selected')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Select all/ })).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
    await user.click(button('Hide'));
    await waitFor(() => expect(sent.map((s) => s.tools.length)).toEqual([45]));
    // One press takes all of it back.
    await user.click(tick('Select this page'));
    expect(screen.queryByText(/selected$/)).toBeNull();
  });

  it('a filter after "Select all" leaves only what it shows to the change', async () => {
    const { user, sent } = mount(many(45));
    await loaded();
    await user.click(tick('Select this page'));
    await user.click(button('Select all 45 found'));
    await user.type(screen.getByRole('searchbox'), 'tool_04');
    expect(await screen.findByText('6 selected')).toBeTruthy();
    await user.click(button('Hide'));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.tools).toEqual([40, 41, 42, 43, 44, 45].map((n) => `tool_0${n}`));
  });

  it('a change that takes its tools out of the list keeps the focus on the page', async () => {
    const { user } = mount(TOOLS, { search: '?seen=hidden' });
    await loaded();
    await user.click(tick('Select all'));
    await user.click(button('Show'));
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('says how many of 501 were changed, reads them again and keeps the rest selected', async () => {
    const { user, sent, state } = mount(many(501), {
      refuse: (n) => (n === 2 ? errorResponse(500, 'internal') : undefined),
    });
    await loaded();
    await user.click(tick('Select this page'));
    await user.click(button('Select all 501 found'));
    const { asked } = state;
    await user.click(button('Hide'));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('500 of 501 tools were changed');
    expect(alert.textContent).toContain('Server error (500)');
    expect(sent.map((s) => s.tools.length)).toEqual([500, 1]);
    expect(state.asked).toBe(asked + 1);
    expect(screen.getByText('1 selected')).toBeTruthy();
    // The rest goes alone.
    await user.click(button('Hide'));
    await waitFor(() => expect(sent.at(-1)!.tools).toEqual(['tool_501']));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });
});

const toTab = async (user: ReturnType<typeof mount>['user'], name: RegExp) =>
  user.click(screen.getByRole('link', { name }));

describe('a look at another tab', () => {
  it('leaves the search, the filters, the page and the selection as they were', async () => {
    const { user, router } = mount(many(45), { search: '?q=tool&seen=seen&page=2' });
    await loaded();
    await user.click(pick('tool_021'));
    await user.click(pick('tool_022'));
    await toTab(user, /^Access/);
    await waitFor(() => expect(router.state.location.search).toBe('?tab=access'));
    await toTab(user, /^Settings/);
    await waitFor(() => expect(router.state.location.search).toBe('?tab=settings'));
    await toTab(user, /^Tools/);
    await loaded();
    expect(router.state.location.search).toBe('?q=tool&seen=seen&page=2');
    expect(screen.getByRole('combobox', { name: 'Agents' }).textContent).toContain('Agents see it');
    expect(shown()[0]).toBe('tool_021');
    expect(screen.getByText('2 selected')).toBeTruthy();
    expect(pick('tool_022').getAttribute('aria-checked')).toBe('true');
  });

  it('does not keep what is no longer among the tools, also when it comes back', async () => {
    const { user, state, queryClient } = mount(many(3));
    const set = async (tools: AdminTool[]) => {
      state.tools = tools;
      await queryClient.invalidateQueries({ queryKey: queryKeys.tools('gitea') });
    };
    await loaded();
    await user.click(pick('tool_001'));
    await user.click(pick('tool_002'));
    await toTab(user, /^Access/);
    await set(many(1));
    await waitFor(() => expect(screen.getByRole('link', { name: 'Tools 1' })).toBeTruthy());
    await set(many(3));
    await waitFor(() => expect(screen.getByRole('link', { name: 'Tools 3' })).toBeTruthy());
    await toTab(user, /^Tools/);
    await loaded();
    expect(screen.getByText('1 selected')).toBeTruthy();
    await set([]);
    await screen.findByText('This server has no tools');
    await set(many(3));
    await loaded();
    expect(screen.queryByText(/selected$/)).toBeNull();
  });

  it('a link to some of the tools leaves the earlier search and the rest of the selection', async () => {
    const { user, router } = mount(TOOLS, { search: '?q=issue' });
    await loaded();
    await user.click(pick('issue_list'));
    await toTab(user, /^Access/);
    await user.click(await screen.findByRole('link', { name: 'Show it' }));
    await loaded();
    expect(router.state.location.search).toBe('?rule=own');
    expect(shown()).toEqual(['repo_drop']);
    expect(screen.queryByText(/selected$/)).toBeNull();
  });
});

it('a change that failed while another tab was open is told at the return', async () => {
  const release: (() => void)[] = [];
  const held = new Promise<void>((resolve) => {
    release.push(resolve);
  });
  const { user, sent, queryClient } = mount(many(501), {
    refuse: (n) => (n === 2 ? held.then(() => errorResponse(500, 'internal')) : undefined),
  });
  await loaded();
  await user.click(tick('Select this page'));
  await user.click(button('Select all 501 found'));
  await user.click(button('Hide'));
  await waitFor(() => expect(sent).toHaveLength(2));
  await user.click(screen.getByRole('link', { name: 'Access' }));
  await waitFor(() => expect(screen.queryByRole('table')).toBeNull());
  release[0]!();
  await waitFor(() => expect(queryClient.isMutating()).toBe(0));
  await user.click(screen.getByRole('link', { name: /^Tools/ }));
  await loaded();
  expect(screen.getByRole('alert').textContent).toContain('500 of 501 tools were changed');
  expect(screen.getByRole('alert').textContent).toContain('Server error (500)');
  expect(screen.getByText('1 selected')).toBeTruthy();
});

const LOST: [string, () => Response][] = [
  ['no answer', () => HttpResponse.error()],
  ['a 502 of a proxy', () => new HttpResponse('Bad gateway', { status: 502 })],
  ['a 504 of a proxy', () => new HttpResponse('Timeout', { status: 504 })],
];

it.each(LOST)('%s to a later part: it may be changed too', async (_, respond) => {
  const { user } = mount(many(501), { refuse: (n) => (n === 2 ? respond() : undefined) });
  await loaded();
  await user.click(tick('Select this page'));
  await user.click(button('Select all 501 found'));
  await user.click(button('Hide'));
  expect(await screen.findByText('At least 500 of 501 tools were changed')).toBeTruthy();
  expect(screen.getByText('1 selected')).toBeTruthy();
});

const UNSURE = 'The tools may have been changed';

it.each(LOST)('%s to the only part: the tools may be changed', async (_, respond) => {
  const { user } = mount(TOOLS, { refuse: respond });
  await loaded();
  await user.click(pick('issue_list'));
  await user.click(button('Hide'));
  expect((await screen.findByRole('alert')).textContent).toContain(UNSURE);
  expect(screen.queryByText('The tools could not be changed')).toBeNull();
  expect(screen.getByText('1 selected')).toBeTruthy();
  // The window of the access says the same.
  const dialog = await openFor(user, '1 tool');
  await user.click(dialog.getByRole('button', { name: 'Save' }));
  expect((await dialog.findByRole('alert')).textContent).toContain(UNSURE);
});

it('the rest of a failed change is selected once, not at every return to the tab', async () => {
  const { user } = mount(many(501), {
    refuse: (n) => (n === 2 ? errorResponse(500, 'internal') : undefined),
  });
  await loaded();
  await user.click(tick('Select this page'));
  await user.click(button('Select all 501 found'));
  await user.click(button('Hide'));
  await screen.findByText('1 selected');
  await user.type(screen.getByRole('searchbox'), 'tool_001');
  await waitFor(() => expect(screen.queryByText('1 selected')).toBeNull());
  await user.click(screen.getByRole('link', { name: 'Access' }));
  await waitFor(() => expect(screen.queryByRole('table')).toBeNull());
  await user.click(screen.getByRole('link', { name: /^Tools/ }));
  await loaded();
  expect(screen.getByText('500 of 501 tools were changed')).toBeTruthy();
  expect(screen.queryByText(/selected$/)).toBeNull();
});

describe('the switch "Agents see it"', () => {
  it('changes that tool alone', async () => {
    const { user, sent } = mount();
    await loaded();
    const seen = screen.getByRole('switch', { name: 'Agents see issue_list' });
    expect(seen.getAttribute('aria-checked')).toBe('true');
    await user.click(seen);
    await waitFor(() =>
      expect(sent).toEqual([{ route: 'hidden', tools: ['issue_list'], rest: { hidden: true } }]),
    );
    await waitFor(() =>
      expect(
        screen.getByRole('switch', { name: 'Agents see issue_list' }).getAttribute('aria-checked'),
      ).toBe('false'),
    );
  });

  it('shows a refusal', async () => {
    const { user } = mount(TOOLS, { refuse: () => errorResponse(500, 'internal') });
    await loaded();
    await user.click(screen.getByRole('switch', { name: 'Agents see issue_list' }));
    expect((await screen.findByRole('alert')).textContent).toContain(
      'The tools could not be changed',
    );
  });
});

describe('who can use the tools', () => {
  it('gives the picked tools one rule, saying that different ones are replaced', async () => {
    const { user, sent } = mount();
    await loaded();
    await user.click(pick('issue_list'));
    await user.click(pick('repo_drop'));
    const dialog = await openFor(user, '2 tools');
    // A hidden tool is nobody's.
    expect(dialog.getByText(/Administrators may use all that are not hidden\.$/)).toBeTruthy();
    expect(dialog.getByText(/“Hide new tools until I check them” in Settings/)).toBeTruthy();
    expect(dialog.getByText(/have different access now/)).toBeTruthy();
    expect(dialog.getByRole('radio', { name: 'Same as the server' })).toBeTruthy();
    await user.click(dialog.getByRole('radio', { name: 'Only some groups and people' }));
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await dialog.findByText('List at least one group or person')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'ops{Enter}');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(sent).toEqual([
        {
          route: 'access',
          tools: ['issue_list', 'repo_drop'],
          rest: { access: { kind: 'groups', groups: ['ops'] } },
        },
      ]),
    );
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(button('Who can use them')));
  });

  it('starts from the rule the tools share, warns of a group the server is closed to, removes it', async () => {
    const { user, sent } = mount(
      [adminTool('a', { access: dev }), adminTool('b', { access: dev })],
      { view: { access: { kind: 'groups', groups: ['ops'] } } },
    );
    await loaded();
    await user.click(tick('Select all'));
    const dialog = await openFor(user, '2 tools');
    expect(dialog.queryByText(/have different access now/)).toBeNull();
    expect(dialog.getByText(/The server is not open to dev/)).toBeTruthy();
    await user.click(dialog.getByRole('radio', { name: 'Same as the server' }));
    expect(dialog.queryByText(/The server is not open/)).toBeNull();
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(sent).toEqual([{ route: 'access', tools: ['a', 'b'], rest: { access: null } }]),
    );
  });

  it('keeps the dialog open with the refusal under the field it is about', async () => {
    const { user } = mount(TOOLS, {
      refuse: () => errorResponse(422, 'invalid_access', 'unknown user 1'),
    });
    await loaded();
    await user.click(pick('repo_drop'));
    const dialog = await openFor(user, '1 tool');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await dialog.findByText('unknown user 1')).toBeTruthy();
    expect(screen.queryByText('The tools could not be changed')).toBeNull();
  });

  it('hands the focus on when its button went out of sight with the selection', async () => {
    // jsdom has no layout: on a phone the buttons are not drawn while nothing is selected.
    Object.defineProperty(Element.prototype, 'checkVisibility', {
      configurable: true,
      value(this: Element) {
        return this.closest('.max-md\\:hidden') === null;
      },
    });
    onTestFinished(() => {
      Reflect.deleteProperty(Element.prototype, 'checkVisibility');
    });
    const { user } = mount(TOOLS, { search: '?rule=same' });
    await loaded();
    await user.click(pick('issue_list'));
    const dialog = await openFor(user, '1 tool');
    await user.click(dialog.getByRole('radio', { name: 'Only some groups and people' }));
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'ops{Enter}');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(shown()).not.toContain('issue_list');
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' })),
    );
  });

  it('closes when only some are changed, and the page tells it', async () => {
    const { user } = mount(many(501), {
      refuse: (n) => (n === 2 ? errorResponse(500, 'internal') : undefined),
    });
    await loaded();
    await user.click(tick('Select this page'));
    await user.click(button('Select all 501 found'));
    const dialog = await openFor(user, '501 tools');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('500 of 501 tools were changed')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByText('1 selected')).toBeTruthy();
  });
});
