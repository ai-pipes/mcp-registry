import type { AccessInput, AdminTool, NewTools } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { ToolsTable } from './ToolsTable.tsx';

const tool = (name: string, over: Partial<AdminTool> = {}): AdminTool => ({
  ref: `gitea.${name}`,
  name,
  title: null,
  description: `Does ${name}`,
  annotations: {},
  inputSchema: {},
  outputSchema: null,
  hidden: false,
  ...over,
});
const dev: AccessInput = { kind: 'groups', groups: ['dev'] };
const TOOLS = [
  tool('issue_create', { annotations: { destructiveHint: true } }),
  tool('issue_list', { annotations: { readOnlyHint: true } }),
  tool('repo_drop', { access: { ...dev, users: ['11111111-1111-4111-8111-111111111111'] } }),
  tool('repo_secret', { hidden: true }),
];

function mount(tools = TOOLS, access: AccessInput = { kind: 'all' }, newTools?: NewTools) {
  const sent: { route: string; body: unknown }[] = [];
  server.use(
    http.get('/api/groups/known', () => HttpResponse.json(['dev', 'ops'])),
    http.get('/api/users', () => HttpResponse.json([])),
    http.put('/api/servers/gitea/tools/:route', async ({ request, params }) => {
      sent.push({ route: String(params.route), body: await request.json() });
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return {
    ...renderWithApp(<ToolsTable slug="gitea" tools={tools} server={{ access, newTools }} />),
    sent,
  };
}

const shown = () =>
  screen
    .getAllByRole('checkbox', { name: /^Select (?!all)/ })
    .map((c) => c.getAttribute('aria-label')!.slice('Select '.length));
const row = (name: string) => within(screen.getByText(name).closest('tr')!);
const button = (name: string) => screen.getByRole('button', { name });
const pick = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });

describe('ToolsTable', () => {
  it('finds tools by text', async () => {
    const { user } = mount();
    await user.type(screen.getByRole('searchbox', { name: 'Search the tools' }), 'ISSUE');
    expect(shown()).toEqual(['issue_create', 'issue_list']);
    await user.type(screen.getByRole('searchbox'), 'zzz');
    expect(screen.getByText('Nothing found')).toBeTruthy();
  });

  it.each([
    ['With their own access', ['repo_drop']],
    ['Hidden', ['repo_secret']],
    ['Claimed read-only', ['issue_list']],
    ['Claimed destructive', ['issue_create']],
    ['Without either claim', ['repo_drop', 'repo_secret']],
  ])('filter "%s"', async (filter, names) => {
    const { user } = mount();
    await user.click(screen.getByRole('combobox', { name: 'Show tools' }));
    await user.click(await screen.findByRole('option', { name: filter }));
    await waitFor(() => expect(shown()).toEqual(names));
  });

  it('shows the rule of a tool and what its server claims about it', () => {
    mount();
    expect(row('repo_drop').getByText('dev, 1 person')).toBeTruthy();
    expect(row('issue_list').getByText('Same as the server')).toBeTruthy();
    expect(row('issue_list').getByText('claims read-only')).toBeTruthy();
    expect(row('issue_create').getByText('claims destructive')).toBeTruthy();
  });

  it('hides all the tools found with one request, and none that are not shown', async () => {
    const { user, sent } = mount();
    expect(button('Hide').hasAttribute('disabled')).toBe(true);
    await user.click(pick('repo_drop'));
    await user.type(screen.getByRole('searchbox'), 'issue');
    expect(screen.getByText('0 selected')).toBeTruthy();
    await user.click(screen.getByRole('checkbox', { name: 'Select all found' }));
    expect(screen.getByText('2 selected')).toBeTruthy();
    await user.click(button('Hide'));
    await waitFor(() =>
      expect(sent).toEqual([
        { route: 'hidden', body: { tools: ['issue_create', 'issue_list'], hidden: true } },
      ]),
    );
    expect(await screen.findByText('Tool visibility updated')).toBeTruthy();
    await user.click(button('Show'));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.body).toMatchObject({ hidden: false });
  });

  it('gives the picked tools one rule, saying that different ones are replaced', async () => {
    const { user, sent } = mount();
    await user.click(pick('issue_list'));
    await user.click(pick('repo_drop'));
    await user.click(button('Access…'));
    const dialog = within(await screen.findByRole('dialog', { name: 'Access to 2 tools' }));
    expect(dialog.getByText(/have different access now/)).toBeTruthy();
    expect(dialog.getByRole('radio', { name: 'Same as the server' })).toBeTruthy();
    await user.click(dialog.getByRole('radio', { name: 'Groups and people only' }));
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await dialog.findByText('List at least one group or person')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'ops{Enter}');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(sent).toEqual([
        {
          route: 'access',
          body: { tools: ['issue_list', 'repo_drop'], access: { kind: 'groups', groups: ['ops'] } },
        },
      ]),
    );
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('starts from the rule the tools share, warns of a group the server is closed to, removes it', async () => {
    const { user, sent } = mount([tool('a', { access: dev }), tool('b', { access: dev })], {
      kind: 'groups',
      groups: ['ops'],
    });
    await user.click(screen.getByRole('checkbox', { name: 'Select all found' }));
    await user.click(button('Access…'));
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.queryByText(/have different access now/)).toBeNull();
    expect(dialog.getByText(/The server is not open to dev/)).toBeTruthy();
    await user.click(dialog.getByRole('radio', { name: 'Same as the server' }));
    expect(dialog.queryByText(/The server is not open/)).toBeNull();
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(sent).toEqual([{ route: 'access', body: { tools: ['a', 'b'], access: null } }]),
    );
  });

  it('keeps the dialog open with the refusal under the field it is about', async () => {
    const { user } = mount();
    server.use(
      http.put('/api/servers/gitea/tools/access', () =>
        HttpResponse.json(
          { error: { code: 'invalid_access', message: 'unknown user 1' } },
          { status: 422 },
        ),
      ),
    );
    await user.click(pick('repo_drop'));
    await user.click(button('Access…'));
    const dialog = within(await screen.findByRole('dialog', { name: 'Access to 1 tool' }));
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await dialog.findByText('unknown user 1')).toBeTruthy();
  });

  it('advises to hide new tools while a rule can be lost with a renamed tool', () => {
    const advice = /A rule belongs to the name of a tool/;
    const { unmount } = mount();
    expect(screen.getByText(advice)).toBeTruthy();
    unmount();
    const hiding = mount(TOOLS, { kind: 'all' }, 'hide');
    expect(screen.queryByText(advice)).toBeNull();
    hiding.unmount();
    mount([tool('a')]);
    expect(screen.queryByText(advice)).toBeNull();
  });
});
