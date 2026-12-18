import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactSummary, folderView } from '../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

/** Answers the kind's list and records the request URLs. */
function listHandler(kind: string, body: unknown[], seen: URL[] = []) {
  return http.get(`/api/artifacts/${kind}`, ({ request }) => {
    seen.push(new URL(request.url));
    return HttpResponse.json({ artifacts: body });
  });
}

/** Answers the kind's list two artifacts a page (the cursor is an offset); records the URLs. */
function pagedHandler(slugs: string[], seen: URL[] = []) {
  return http.get('/api/artifacts/skill', ({ request }) => {
    const url = new URL(request.url);
    seen.push(url);
    const from = Number(url.searchParams.get('cursor') ?? 0);
    return HttpResponse.json({
      artifacts: slugs.slice(from, from + 2).map((slug) => artifactSummary({ slug, name: slug })),
      ...(from + 2 < slugs.length && { nextCursor: String(from + 2) }),
    });
  });
}

const shownSkills = () =>
  screen
    .getAllByRole('link')
    .map((a) => a.getAttribute('href') ?? '')
    .filter((href) => /^\/skills\/s\d$/.test(href));

describe('ArtifactListPage', () => {
  it('lists skills with folder, version and a link', async () => {
    signIn();
    server.use(listHandler('skill', [artifactSummary()]), foldersHandler());
    renderWithApp(routes, { route: '/skills' });
    const link = await screen.findByRole('link', { name: 'deploy-docker' });
    expect(link.getAttribute('href')).toBe('/skills/deploy-docker');
    expect(screen.getByText('v1')).toBeTruthy();
    expect(screen.getByText('General')).toBeTruthy();
    expect(screen.getByText('Deploy with Docker')).toBeTruthy();
  });

  it('"Show more" adds the next page until the last, with the filters', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(pagedHandler(['s1', 's2', 's3', 's4', 's5'], seen), foldersHandler());
    const user = userEvent.setup();
    renderWithApp(routes, { route: '/skills?folder=general&status=all' });
    await screen.findByRole('link', { name: 's2' });
    expect(shownSkills()).toEqual(['/skills/s1', '/skills/s2']);
    await user.click(screen.getByRole('button', { name: 'Show more' }));
    await screen.findByRole('link', { name: 's4' });
    await user.click(screen.getByRole('button', { name: 'Show more' }));
    await screen.findByRole('link', { name: 's5' });
    expect(shownSkills()).toEqual([1, 2, 3, 4, 5].map((n) => `/skills/s${n}`));
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
    expect(seen.map((u) => u.search)).toEqual([
      '?status=all&folder=general',
      '?status=all&folder=general&cursor=2',
      '?status=all&folder=general&cursor=4',
    ]);
  });

  it('a page that fails leaves the shown ones and can be asked for again', async () => {
    signIn();
    server.use(
      http.get('/api/artifacts/skill', ({ request }) =>
        new URL(request.url).searchParams.has('cursor')
          ? errorResponse(422, 'invalid_request', 'cursor: is not a cursor of this listing')
          : HttpResponse.json({
              artifacts: [artifactSummary({ slug: 's1', name: 's1' })],
              nextCursor: '2',
            }),
      ),
      foldersHandler(),
    );
    const user = userEvent.setup();
    renderWithApp(routes, { route: '/skills' });
    await user.click(await screen.findByRole('button', { name: 'Show more' }));
    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(shownSkills()).toEqual(['/skills/s1']);
    server.use(pagedHandler(['s1', 's2', 's3']));
    await user.click(screen.getByRole('button', { name: 'Show more' }));
    await screen.findByRole('link', { name: 's3' });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a never-published skill shows "Pending review" instead of a version', async () => {
    signIn();
    server.use(
      listHandler('skill', [artifactSummary({ version: null, hasPending: true })]),
      foldersHandler(),
    );
    renderWithApp(routes, { route: '/skills' });
    expect(await screen.findByText('Pending review')).toBeTruthy();
    expect(screen.queryByText(/^v\d/, { selector: 'span' })).toBeNull();
  });

  it('marks archived artifacts', async () => {
    signIn();
    server.use(listHandler('skill', [artifactSummary({ status: 'archived' })]), foldersHandler());
    renderWithApp(routes, { route: '/skills?status=archived' });
    expect(await screen.findByText('Archived', { selector: '[data-slot=badge]' })).toBeTruthy();
  });

  it('searching sends q and shows the count', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(listHandler('skill', [artifactSummary()], seen), foldersHandler());
    const user = userEvent.setup();
    const { router } = renderWithApp(routes, { route: '/skills' });
    await screen.findByRole('link', { name: 'deploy-docker' });
    await user.type(screen.getByRole('searchbox', { name: 'Search' }), 'docker{Enter}');
    expect(await screen.findByText('1 skill found')).toBeTruthy();
    expect(seen.at(-1)?.searchParams.get('q')).toBe('docker');
    expect(router.state.location.search).toBe('?q=docker');
  });

  it('the status filter sends status=archived and is disabled while searching', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(listHandler('skill', [], seen), foldersHandler());
    const user = userEvent.setup();
    renderWithApp(routes, { route: '/skills' });
    await user.click(await screen.findByRole('combobox', { name: 'Status' }));
    await user.click(await screen.findByRole('option', { name: 'Archived' }));
    await waitFor(() => expect(seen.at(-1)?.searchParams.get('status')).toBe('archived'));

    await user.type(screen.getByRole('searchbox', { name: 'Search' }), 'x{Enter}');
    await waitFor(() => expect(seen.at(-1)?.searchParams.get('q')).toBe('x'));
    expect(seen.at(-1)?.searchParams.has('status')).toBe(false);
    expect(screen.getByRole('combobox', { name: 'Status' }).hasAttribute('disabled')).toBe(true);
  });

  it('the folder filter sends folder and marks archived folders', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(
      listHandler('skill', [], seen),
      foldersHandler([
        folderView(),
        folderView({ slug: 'old', name: 'Old', status: 'archived', canPublish: false }),
      ]),
    );
    const user = userEvent.setup();
    renderWithApp(routes, { route: '/skills' });
    await user.click(await screen.findByRole('combobox', { name: 'Folder' }));
    await user.click(await screen.findByRole('option', { name: 'Old (archived)' }));
    await waitFor(() => expect(seen.at(-1)?.searchParams.get('folder')).toBe('old'));
  });

  it('searching an archived folder shows "Nothing found", not an error', async () => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    renderWithApp(routes, { route: '/skills?folder=old&q=x' });
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByText('0 skills found')).toBeTruthy();
  });

  it('an unknown folder in a search shows the server message', async () => {
    signIn();
    server.use(
      http.get('/api/artifacts/skill', () =>
        errorResponse(404, 'not_found', 'folder "x" not found'),
      ),
      foldersHandler(),
    );
    renderWithApp(routes, { route: '/skills?folder=x&q=y' });
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('folder "x" not found')).toBeTruthy();
  });

  it('shows the empty state without a filter', async () => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    renderWithApp(routes, { route: '/skills' });
    expect(await screen.findByText('No skills yet')).toBeTruthy();
  });

  it('"New skill" appears only when some active folder can be published into', async () => {
    signIn();
    server.use(
      listHandler('skill', []),
      foldersHandler([
        folderView({ canPublish: false }),
        folderView({ slug: 'old', name: 'Old', status: 'archived' }),
      ]),
    );
    renderWithApp(routes, { route: '/skills' });
    await screen.findByText('No skills yet');
    expect(screen.queryByRole('link', { name: 'New skill' })).toBeNull();
  });

  it('"New skill" links to the new page when a folder can be published into', async () => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    renderWithApp(routes, { route: '/skills' });
    const link = await screen.findByRole('link', { name: 'New skill' });
    expect(link.getAttribute('href')).toBe('/skills/new');
  });

  it('the subagent list reads /api/artifacts/subagent and links to /subagents/<slug>', async () => {
    signIn();
    server.use(
      listHandler('subagent', [
        artifactSummary({ kind: 'subagent', slug: 'code-reviewer', name: 'code-reviewer' }),
      ]),
      foldersHandler(),
    );
    renderWithApp(routes, { route: '/subagents' });
    const link = await screen.findByRole('link', { name: 'code-reviewer' });
    expect(link.getAttribute('href')).toBe('/subagents/code-reviewer');
    expect(screen.getByRole('link', { name: 'New subagent' })).toBeTruthy();
  });

  it('the menu offers Skills and Subagents right after Catalog', async () => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    renderWithApp(routes, { route: '/skills' });
    const nav = await screen.findByRole('navigation', { name: 'Navigation' });
    const names = within(nav)
      .getAllByRole('link')
      .map((a) => a.textContent);
    expect(names.slice(0, 3)).toEqual(['Catalog', 'Skills', 'Subagents']);
  });
});
