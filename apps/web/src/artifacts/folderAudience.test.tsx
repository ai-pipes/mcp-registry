import type { FolderView } from '@mcp/contracts';
import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView } from '../../test/fixtures.ts';
import { artifactPageHandlers, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

// Where a folder is chosen, its audience stands next to its name, as text; a folder the
// server says nothing about carries no guess.
const open = folderView({ audience: 'everyone' });
const closed = folderView({ slug: 'ops', name: 'Ops', audience: 'restricted' });
const silent = folderView({ slug: 'silent', name: 'Silent' });
const reviewed = folderView({
  slug: 'reviewed',
  name: 'Reviewed',
  audience: 'restricted',
  review: 'required',
});

function setup(route: string, folders: FolderView[]) {
  signIn('member');
  server.use(
    ...artifactPageHandlers(folders),
    http.get('/api/folders', () => HttpResponse.json(folders)),
    http.get('/api/artifacts/:kind', () => HttpResponse.json({ artifacts: [] })),
    http.get('/api/artifacts/skill/deploy-docker', () => HttpResponse.json(artifactView())),
  );
  return renderWithApp(routes, { route }).user;
}

const picker = () => screen.findByRole('combobox', { name: 'Folder' });
/** The value shown, without the arrow of the select's icon. */
const shown = (el: HTMLElement) => el.textContent?.replace('▼', '');
const described = (el: HTMLElement) =>
  (el.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .map((id) => document.getElementById(id)?.textContent ?? '')
    .join('');

describe('the audience of a folder', () => {
  it.each(['skill', 'subagent'])('follows the choice when creating a %s', async (kind) => {
    const user = setup(`/${kind}s/new`, [open, closed, silent, reviewed]);
    const folder = await picker();
    expect(shown(folder)).toBe('Choose a folder…');
    expect(described(folder)).toBe('');

    await user.click(folder);
    const options = await screen.findAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual([
      'General — Visible to everyone',
      'Ops — Restricted',
      'Reviewed — Restricted',
      'Silent',
    ]);
    await user.click(screen.getByRole('option', { name: 'General — Visible to everyone' }));
    expect(described(folder)).toContain('Everyone who can sign in will see it.');

    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Ops — Restricted' }));
    expect(shown(folder)).toBe('Ops — Restricted');
    const some = 'Only some groups and people will see it.';
    expect(described(folder)).toContain(some);
    expect(described(folder)).not.toContain('A reviewer approves it first.');

    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Reviewed — Restricted' }));
    expect(described(folder)).toContain(some);
    expect(described(folder)).toContain('A reviewer approves it first.');

    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Silent' }));
    expect(shown(folder)).toBe('Silent');
    expect(screen.queryByText(/will see it/)).toBeNull();
  });

  it('labels the folders of the move dialog', async () => {
    const user = setup('/skills/deploy-docker', [open, closed, silent]);
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const folder = await screen.findByRole('combobox', { name: 'From General to' });
    expect(shown(folder)).toBe('Choose a folder…');
    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Ops — Restricted' }));
    expect(shown(folder)).toBe('Ops — Restricted');
    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Silent' }));
    expect(shown(folder)).toBe('Silent');
  });
});
