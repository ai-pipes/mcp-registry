import type { FolderView } from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView } from '../../test/fixtures.ts';
import { artifactPageHandlers, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

// Where a folder is chosen or listed, its audience stands next to its name, as text; a folder the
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

const row = async (name: string) =>
  within((await screen.findByRole('link', { name })).closest('tr')!);

describe('the audience of a folder', () => {
  it.each(['skill', 'subagent'])('follows the choice when creating a %s', async (kind) => {
    const user = setup(`/${kind}s/new`, [open, closed, silent, reviewed]);
    const folder = await picker();
    expect(shown(folder)).toBe('General — Visible to everyone');
    expect(described(folder)).toBe(
      `After publishing, everyone who can sign in will see this ${kind}.`,
    );

    await user.click(folder);
    const options = await screen.findAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual([
      'General — Visible to everyone',
      'Ops — Restricted',
      'Reviewed — Restricted',
      'Silent',
    ]);
    await user.click(screen.getByRole('option', { name: 'Ops — Restricted' }));
    expect(shown(folder)).toBe('Ops — Restricted');
    const some = `After publishing, only some groups and people will see this ${kind}.`;
    expect(described(folder)).toBe(some);

    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Reviewed — Restricted' }));
    expect(described(folder)).toBe(`${some} A reviewer has to approve it first.`);

    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Silent' }));
    expect(shown(folder)).toBe('Silent');
    expect(described(folder)).toBe('');
    expect(screen.queryByText(/After publishing/)).toBeNull();
  });

  it('labels the folders of the move dialog', async () => {
    const user = setup('/skills/deploy-docker', [open, closed, silent]);
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const folder = await picker();
    expect(shown(folder)).toBe('Ops — Restricted');
    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Silent' }));
    expect(shown(folder)).toBe('Silent');
  });

  it('is in the folder list, only where the server tells it', async () => {
    setup('/folders', [open, closed, silent]);
    expect((await row('General')).getByText('Visible to everyone')).toBeTruthy();
    expect((await row('Ops')).getByText('Restricted')).toBeTruthy();
    const none = await row('Silent');
    expect(none.queryByText('Restricted')).toBeNull();
    expect(none.queryByText('Visible to everyone')).toBeNull();
  });
});
