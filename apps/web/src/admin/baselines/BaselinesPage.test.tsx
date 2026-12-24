import { CheckBaselineRequest, type Baseline, type UserSummary } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactSummary, baseline, folderView } from '../../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';

interface Calls {
  checks: unknown[];
  baselineGets: number;
  puts: { slug: string; body: unknown }[];
  deletes: string[];
}

function setup(
  rows: Baseline[],
  put: () => Response = () => new HttpResponse(null, { status: 204 }),
): Calls {
  const calls: Calls = { checks: [], baselineGets: 0, puts: [], deletes: [] };
  server.use(
    foldersHandler([folderView({ slug: 'general', name: 'General stuff' })]),
    http.get('/api/baselines', () => {
      calls.baselineGets += 1;
      return HttpResponse.json(rows);
    }),
    // One skill a page: the picker must follow the cursor to offer the second.
    http.get('/api/artifacts/skill', ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.has('cursor')
          ? { artifacts: [artifactSummary({ slug: 'code-review', name: 'code-review' })] }
          : { artifacts: [artifactSummary()], nextCursor: 'n' },
      ),
    ),
    http.get('/api/groups/known', () => HttpResponse.json(['dev', 'ops'])),
    http.get('/api/users', () => HttpResponse.json([] as UserSummary[])),
    http.put('/api/baselines/:slug', async ({ request, params }) => {
      calls.puts.push({ slug: String(params.slug), body: await request.json() });
      return put();
    }),
    http.post('/api/baselines/:slug/check', async ({ request }) => {
      const body = CheckBaselineRequest.parse(await request.json());
      calls.checks.push(body);
      const groups = body.access.kind === 'groups' ? body.access.groups : [];
      return HttpResponse.json({
        folder: { slug: 'general', name: 'General stuff' },
        unreached: {
          everyone: body.access.kind === 'all',
          groups: groups.filter((g) => g === 'qa'),
          people: [],
        },
      });
    }),
    http.delete('/api/baselines/:slug', ({ params }) => {
      calls.deletes.push(String(params.slug));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return calls;
}

const PERSON = '99999999-9999-4999-8999-999999999999';

const rows = [
  baseline(),
  baseline({
    skill: 'code-review',
    access: { kind: 'groups', groups: ['dev', 'qa'], users: [PERSON] },
    mode: 'required',
  }),
];

describe('BaselinesPage', () => {
  it('a refusal of the list shows the server text', async () => {
    signIn('admin');
    setup([]);
    server.use(http.get('/api/baselines', () => errorResponse(403, 'forbidden', 'admins only')));
    renderWithApp(routes, { route: '/admin/baselines' });
    expect(await screen.findByText('admins only')).toBeTruthy();
  });

  it('lists skill, folder, access summary and mode', async () => {
    signIn('admin');
    setup(rows);
    renderWithApp(routes, { route: '/admin/baselines' });
    const first = (await screen.findByRole('link', { name: 'deploy-docker' })).closest('tr')!;
    expect(within(first).getByRole('link', { name: 'deploy-docker' }).getAttribute('href')).toBe(
      '/skills/deploy-docker',
    );
    expect(within(first).getByText('General stuff')).toBeTruthy();
    expect(within(first).getByText('Everyone')).toBeTruthy();
    expect(within(first).getByText('Default')).toBeTruthy();
    const second = screen.getByRole('link', { name: 'code-review' }).closest('tr')!;
    expect(within(second).getByText('2 groups, 1 person')).toBeTruthy();
    expect(within(second).getByText('Required')).toBeTruthy();
  });

  it('an admin adds a required baseline for a group', async () => {
    signIn('admin');
    const calls = setup([]);
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    await user.click(await screen.findByRole('button', { name: 'Add baseline' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('combobox', { name: 'Skill' }));
    await user.click(await screen.findByRole('option', { name: 'code-review' }));
    await user.click(within(dialog).getByRole('radio', { name: 'Groups and people only' }));
    const groups = within(dialog).getByRole('combobox', { name: 'Groups' });
    await user.type(groups, 'dev{Enter}');
    expect(within(dialog).getByText(/may hide it/)).toBeTruthy();
    expect(within(dialog).getByText(/cannot be hidden/)).toBeTruthy();
    await user.click(within(dialog).getByRole('radio', { name: 'Required' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(calls.puts).toEqual([
        {
          slug: 'code-review',
          body: { access: { kind: 'groups', groups: ['dev'] }, mode: 'required' },
        },
      ]),
    );
    expect(await screen.findByText('Baseline saved')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(calls.baselineGets).toBeGreaterThan(1));
  });

  it('editing a baseline keeps its skill fixed', async () => {
    signIn('admin');
    const calls = setup(rows);
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    const row = (await screen.findByRole('link', { name: 'code-review' })).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Edit' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).queryByRole('combobox', { name: 'Skill' })).toBeNull();
    expect(within(dialog).getByText('code-review')).toBeTruthy();
    expect(
      within(dialog).getByRole('radio', { name: 'Required' }).getAttribute('aria-checked'),
    ).toBe('true');
    await user.click(within(dialog).getByRole('radio', { name: 'Default' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(calls.puts).toHaveLength(1));
    expect(calls.puts[0]).toEqual({
      slug: 'code-review',
      body: {
        access: { kind: 'groups', groups: ['dev', 'qa'], users: [PERSON] },
        mode: 'default',
      },
    });
  });

  it('warns about a group that does not see the folder, before saving', async () => {
    signIn('admin');
    const calls = setup(rows);
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    const row = (await screen.findByRole('link', { name: 'code-review' })).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Edit' }));
    const dialog = within(await screen.findByRole('dialog'));
    const warning = /The folder “General stuff” is not visible to the group qa/;
    expect(await dialog.findByText(warning)).toBeTruthy();
    await user.click(dialog.getByRole('button', { name: 'Remove group qa' }));
    await waitFor(() => expect(dialog.queryByText(warning)).toBeNull());
    await user.click(dialog.getByRole('radio', { name: 'Everyone' }));
    expect(await dialog.findByText(/is not visible to everyone/)).toBeTruthy();
    expect(calls.puts).toEqual([]);
  });

  it('nothing is checked before a skill and somebody to give it to are chosen', async () => {
    signIn('admin');
    const calls = setup([]);
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    await user.click(await screen.findByRole('button', { name: 'Add baseline' }));
    const dialog = within(await screen.findByRole('dialog'));
    await user.click(dialog.getByRole('radio', { name: 'Groups and people only' }));
    await user.click(dialog.getByRole('combobox', { name: 'Skill' }));
    await user.click(await screen.findByRole('option', { name: 'code-review' }));
    expect(calls.checks).toEqual([]);
  });

  it('the options are chosen by their text', async () => {
    signIn('admin');
    setup([]);
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    await user.click(await screen.findByRole('button', { name: 'Add baseline' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByText('Groups and people only'));
    expect(
      within(dialog)
        .getByRole('radio', { name: 'Groups and people only' })
        .getAttribute('aria-checked'),
    ).toBe('true');
    await user.click(within(dialog).getByText('Required'));
    expect(
      within(dialog).getByRole('radio', { name: 'Required' }).getAttribute('aria-checked'),
    ).toBe('true');
  });

  it("a refusal of an edited baseline's skill describes the skill", async () => {
    signIn('admin');
    setup(rows, () => errorResponse(404, 'not_found', 'skill not found'));
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    const row = (await screen.findByRole('link', { name: 'code-review' })).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Edit' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const error = await within(dialog).findByText('skill not found');
    const skill = within(dialog).getByRole('group', { name: 'Skill' });
    expect(skill.getAttribute('aria-describedby')).toBe(error.id);
    expect(error.id).not.toBe('');
  });

  it('shows invalid_access under the access fieldset and not_found under the skill', async () => {
    signIn('admin');
    // One refusal per save, in order.
    const refusals = [
      () => errorResponse(422, 'invalid_access', 'invalid group name'),
      () => errorResponse(422, 'invalid_request', 'access.groups.0: must not be empty'),
      () => errorResponse(404, 'not_found', 'skill not found'),
    ];
    const calls = setup([], () => refusals.shift()!());
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    await user.click(await screen.findByRole('button', { name: 'Add baseline' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('combobox', { name: 'Skill' }));
    await user.click(await screen.findByRole('option', { name: 'deploy-docker' }));
    await user.click(within(dialog).getByRole('radio', { name: 'Groups and people only' }));
    await user.type(within(dialog).getByRole('combobox', { name: 'Groups' }), 'bad name{Enter}');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('invalid group name')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('must not be empty')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('skill not found')).toBeTruthy();
    expect(calls.puts.length).toBe(3);
  });

  it('remove asks and sends DELETE', async () => {
    signIn('admin');
    const calls = setup(rows);
    const { user } = renderWithApp(routes, { route: '/admin/baselines' });
    const row = (await screen.findByRole('link', { name: 'deploy-docker' })).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Remove' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(calls.deletes).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }));
    expect(await screen.findByText('Baseline removed')).toBeTruthy();
    expect(calls.deletes).toEqual(['deploy-docker']);
  });

  it('a member opening /admin/baselines sees Access denied and no baselines request', async () => {
    signIn('member');
    const calls = setup(rows);
    renderWithApp(routes, { route: '/admin/baselines' });
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(calls.baselineGets).toBe(0);
  });
});
