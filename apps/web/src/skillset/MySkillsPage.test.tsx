import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { folderView, skillSetEntry } from '../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const ops = { slug: 'ops', name: 'Ops' };

interface Seen {
  posts: { path: string; body: unknown }[];
  puts: { path: string; body: unknown }[];
}

function setup(entries: SkillSetEntry[], choices: SkillSetChoices): Seen {
  const seen: Seen = { posts: [], puts: [] };
  server.use(
    foldersHandler([folderView()]),
    http.get('/api/skill-set', () => HttpResponse.json(entries)),
    http.get('/api/skill-set/choices', () => HttpResponse.json(choices)),
    http.post('/api/skill-set/:action', async ({ request, params }) => {
      seen.posts.push({ path: String(params.action), body: await request.json() });
      return new HttpResponse(null, { status: 204 });
    }),
    http.put('/api/skill-set/hidden/:slug', async ({ request, params }) => {
      seen.puts.push({ path: String(params.slug), body: await request.json() });
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return seen;
}

const row = (name: string) => screen.getByRole('link', { name }).closest('li')!;

const entries = [
  skillSetEntry({ slug: 'req', name: 'Required skill', required: true }),
  skillSetEntry({ slug: 'mine', name: 'Mine skill', version: 3 }),
  skillSetEntry({ slug: 'fromf', name: 'Folder skill', folder: ops }),
  skillSetEntry({ slug: 'plain', name: 'Plain skill' }),
];
const choices: SkillSetChoices = { skills: ['mine'], folders: ['ops'], hidden: ['old'] };

describe('MySkillsPage', () => {
  it.each(['/api/skill-set', '/api/skill-set/choices'])(
    'a refusal of %s shows the server text',
    async (path) => {
      signIn();
      setup(entries, choices);
      server.use(http.get(path, () => errorResponse(403, 'forbidden', 'not for you')));
      renderWithApp(routes, { route: '/my-skills' });
      expect(await screen.findByText('not for you')).toBeTruthy();
    },
  );

  it('shows the set with required, subscribed, folder and default reasons', async () => {
    signIn();
    setup(entries, choices);
    renderWithApp(routes, { route: '/my-skills' });
    expect(await screen.findByRole('heading', { name: 'Your skill set' })).toBeTruthy();
    await screen.findByRole('link', { name: 'Plain skill' });
    expect(screen.getByText(/receive over MCP/)).toBeTruthy();
    const link = screen.getByRole('link', { name: 'Mine skill' });
    expect(link.getAttribute('href')).toBe('/skills/mine');
    expect(within(row('Required skill')).getByText('Required')).toBeTruthy();
    const mine = within(row('Mine skill'));
    expect(mine.getByText('Subscribed')).toBeTruthy();
    expect(mine.getByText('v3')).toBeTruthy();
    expect(mine.getByText('General')).toBeTruthy();
    expect(within(row('Folder skill')).getByText('From folder Ops')).toBeTruthy();
    expect(within(row('Plain skill')).getByText('Default')).toBeTruthy();
    expect(within(row('Mine skill')).queryByText('Default')).toBeNull();
  });

  it('hide is offered only for a default-only entry and sends hidden: true', async () => {
    signIn();
    const seen = setup(entries, choices);
    const { user } = renderWithApp(routes, { route: '/my-skills' });
    await screen.findByRole('link', { name: 'Plain skill' });
    expect(screen.getAllByRole('button', { name: 'Hide' })).toHaveLength(1);
    await user.click(within(row('Plain skill')).getByRole('button', { name: 'Hide' }));
    expect(await screen.findByText('Skill hidden')).toBeTruthy();
    expect(seen.puts).toEqual([{ path: 'plain', body: { hidden: true } }]);
  });

  it('a required entry has neither Hide nor Remove', async () => {
    signIn();
    setup(entries, choices);
    renderWithApp(routes, { route: '/my-skills' });
    await screen.findByRole('link', { name: 'Plain skill' });
    const req = within(row('Required skill'));
    expect(req.queryByRole('button', { name: 'Hide' })).toBeNull();
    expect(req.queryByRole('button', { name: 'Remove' })).toBeNull();
  });

  it('a required entry says why it cannot be removed; other entries do not', async () => {
    signIn();
    setup(entries, choices);
    renderWithApp(routes, { route: '/my-skills' });
    await screen.findByRole('link', { name: 'Plain skill' });
    const hint = 'Required by an administrator, so it stays in your set and cannot be removed.';
    expect(within(row('Required skill')).getByText(hint)).toBeTruthy();
    expect(screen.getAllByText(hint)).toHaveLength(1);
  });

  it('a required entry that is also subscribed can still be removed (F12)', async () => {
    signIn();
    setup(entries, { ...choices, skills: ['mine', 'req'] });
    renderWithApp(routes, { route: '/my-skills' });
    await screen.findByRole('link', { name: 'Plain skill' });
    const req = within(row('Required skill'));
    expect(req.getByRole('button', { name: 'Remove' })).toBeTruthy();
    expect(req.queryByRole('button', { name: 'Hide' })).toBeNull();
  });

  it('remove unsubscribes the skill; unsubscribe drops a folder; show again unhides', async () => {
    signIn();
    const seen = setup(entries, choices);
    const { user } = renderWithApp(routes, { route: '/my-skills' });
    await screen.findByRole('link', { name: 'Plain skill' });
    await user.click(within(row('Mine skill')).getByRole('button', { name: 'Remove' }));
    expect(await screen.findByText('Skill removed from your set')).toBeTruthy();
    const folders = screen.getByRole('region', { name: 'Subscribed folders' });
    expect(within(folders).getByText('Ops')).toBeTruthy();
    await user.click(within(folders).getByRole('button', { name: 'Unsubscribe' }));
    const hidden = screen.getByRole('region', { name: 'Hidden skills' });
    expect(within(hidden).getByText('old')).toBeTruthy();
    await user.click(within(hidden).getByRole('button', { name: 'Show again' }));
    await screen.findByText('Skill is back in your set');
    expect(seen.posts).toEqual([
      { path: 'unsubscribe', body: { skill: 'mine' } },
      { path: 'unsubscribe', body: { folder: 'ops' } },
    ]);
    expect(seen.puts).toEqual([{ path: 'old', body: { hidden: false } }]);
  });

  it('an empty set says so and links to the skills', async () => {
    signIn();
    setup([], { skills: [], folders: [], hidden: [] });
    renderWithApp(routes, { route: '/my-skills' });
    expect(await screen.findByText('Your skill set is empty')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Browse skills' }).getAttribute('href')).toBe(
      '/skills',
    );
    expect(screen.getByText('You are not subscribed to any folder')).toBeTruthy();
    expect(screen.getByText('You have hidden no skills')).toBeTruthy();
  });

  it('the member menu lists My skills between Folders and Reviews, the admin menu Baselines', async () => {
    signIn('member');
    setup([], { skills: [], folders: [], hidden: [] });
    const first = renderWithApp(routes, { route: '/my-skills' });
    const nav = await screen.findByRole('navigation', { name: 'Navigation' });
    await screen.findByText('Your skill set is empty');
    expect(
      within(nav)
        .getAllByRole('link')
        .map((l) => l.textContent),
    ).toEqual([
      'Catalog',
      'Skills',
      'Subagents',
      'Folders',
      'My skills',
      'Reviews',
      'Connections',
      'Tokens',
    ]);
    first.unmount();
    signIn('admin');
    server.use(http.get('/api/baselines', () => HttpResponse.json([])));
    renderWithApp(routes, { route: '/admin/baselines' });
    const adminNav = await screen.findByRole('navigation', { name: 'Navigation' });
    await screen.findByText('No baselines yet');
    expect(
      within(adminNav)
        .getAllByRole('link')
        .map((l) => l.textContent),
    ).toEqual([
      'Catalog',
      'Skills',
      'Subagents',
      'Folders',
      'My skills',
      'Reviews',
      'Connections',
      'Tokens',
      'Servers',
      'Users',
      'Groups',
      'Baselines',
      'Call log',
      'Audit',
      'Agents registry',
    ]);
  });
});
