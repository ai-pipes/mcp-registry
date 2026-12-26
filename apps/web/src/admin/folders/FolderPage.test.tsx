import { act, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, onTestFinished } from 'vite-plus/test';
import { folderView } from '../../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { routes } from '@/app/routes.tsx';

const ops = folderView({ slug: 'ops', name: 'Ops', description: 'Operations skills' });

async function fillCreate(
  user: ReturnType<typeof renderWithApp>['user'],
  values: { slug?: string; name?: string; description?: string },
) {
  if (values.slug !== undefined) await user.type(await screen.findByLabelText('Slug'), values.slug);
  if (values.name !== undefined) await user.type(screen.getByLabelText('Name'), values.name);
  if (values.description !== undefined) {
    await user.type(screen.getByLabelText('Description'), values.description);
  }
}

describe('FolderPage', () => {
  it('a refusal of the folders shows the server text', async () => {
    signIn('admin');
    server.use(
      http.get('/api/folders', () =>
        errorResponse(422, 'invalid_request', 'status: must be active, archived or all'),
      ),
    );
    renderWithApp(routes, { route: '/admin/folders/ops' });
    expect(await screen.findByText('status: must be active, archived or all')).toBeTruthy();
  });

  it('an admin creates a folder and lands on its page', async () => {
    signIn('admin');
    let body: unknown;
    server.use(
      foldersHandler([folderView()]),
      http.post('/api/folders', async ({ request }) => {
        body = await request.json();
        server.use(foldersHandler([folderView(), ops]));
        return HttpResponse.json(ops, { status: 201 });
      }),
    );
    const { user, router } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: ' Ops ', description: 'Operations skills' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/admin/folders/ops'));
    expect(body).toEqual({ slug: 'ops', name: 'Ops', description: 'Operations skills' });
    expect(await screen.findByRole('heading', { name: 'Ops' })).toBeTruthy();
    expect(await screen.findByText('Folder created')).toBeTruthy();
  });

  it('links back to the folder list', async () => {
    signIn('admin');
    server.use(foldersHandler());
    renderWithApp(routes, { route: '/admin/folders/new' });
    expect((await screen.findByRole('link', { name: '← Folders' })).getAttribute('href')).toBe(
      '/folders',
    );
  });

  it('"exists" shows under the slug field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () => errorResponse(409, 'exists', 'folder exists')),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    const slug = await screen.findByLabelText('Slug');
    await waitFor(() => expect(slug.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('A folder with this slug already exists')).toBeTruthy();
  });

  it('an invalid_request "name: …" shows under the name field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () =>
        errorResponse(422, 'invalid_request', 'name: must not be empty'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    const name = await screen.findByLabelText('Name');
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('name: must not be empty')).toBeTruthy();
    expect(screen.getByLabelText('Slug').getAttribute('aria-invalid')).toBeNull();
  });

  it('an invalid_folder about the description shows under the description field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () =>
        errorResponse(422, 'invalid_folder', 'folder description must be 1-1000 characters'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    const description = await screen.findByLabelText('Description');
    await waitFor(() => expect(description.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('folder description must be 1-1000 characters')).toBeTruthy();
    expect(screen.getByLabelText('Name').getAttribute('aria-invalid')).toBeNull();
  });

  it('an invalid_folder about the name shows under the name field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () =>
        errorResponse(422, 'invalid_folder', 'folder name must be 1-100 characters'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    const name = await screen.findByLabelText('Name');
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('folder name must be 1-100 characters')).toBeTruthy();
  });

  it('refuses a NUL character in the name or description before any request', async () => {
    signIn('admin');
    server.use(foldersHandler()); // no POST handler: a request would fail the test
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'O\u0000ps', description: 'd\u0000' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    expect(await screen.findAllByText('Must not contain a NUL character')).toHaveLength(2);
  });

  it('checks the bounds before any request', async () => {
    signIn('admin');
    server.use(foldersHandler()); // no POST handler: a request would fail the test
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'Bad Slug', name: '   ', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    expect(
      await screen.findByText('Use lower-case letters, digits and single hyphens, up to 64'),
    ).toBeTruthy();
    expect(screen.getByText('Enter a name')).toBeTruthy();
  });

  it('counts the name in code points, after trimming', async () => {
    signIn('admin');
    server.use(foldersHandler());
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: '😀'.repeat(101), description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create folder' }));
    expect(await screen.findByText('At most 100 characters')).toBeTruthy();
  });

  it('editing saves name and description with PUT', async () => {
    signIn('admin');
    let body: unknown;
    server.use(
      foldersHandler([folderView(), ops]),
      http.put('/api/folders/ops', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ ...ops, name: 'Operations', description: 'Run books' });
      }),
    );
    const { user, router } = renderWithApp(routes, { route: '/admin/folders/ops' });
    const name = await screen.findByLabelText('Name');
    expect(name).toHaveProperty('value', 'Ops');
    expect(screen.queryByLabelText('Slug')).toBeNull();
    await user.clear(name);
    await user.type(name, 'Operations');
    const description = screen.getByLabelText('Description');
    await user.clear(description);
    await user.type(description, 'Run books');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Folder saved')).toBeTruthy();
    expect(body).toEqual({ name: 'Operations', description: 'Run books' });
    expect(router.state.location.pathname).toBe('/admin/folders/ops');
  });

  it('a failed refetch of the folders keeps what was typed', async () => {
    signIn('admin');
    server.use(foldersHandler([folderView(), ops]));
    const { user, queryClient } = renderWithApp(routes, { route: '/admin/folders/ops' });
    const again = () => act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
    const name = await screen.findByLabelText('Name');
    await user.type(name, ' and more');
    server.use(http.get('/api/folders', () => errorResponse(500, 'internal')));
    await again();
    expect(queryClient.getQueryState(['folders', 'all'])?.status).toBe('error');
    server.use(foldersHandler([folderView(), ops]));
    await again();
    expect(name.isConnected).toBe(true);
    expect(name).toHaveProperty('value', 'Ops and more');
  });

  it('a refetch that refuses the folders closes the form', async () => {
    signIn('admin');
    server.use(foldersHandler([folderView(), ops]));
    const { queryClient } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await screen.findByLabelText('Name');
    server.use(http.get('/api/folders', () => errorResponse(403, 'forbidden')));
    await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(screen.queryByLabelText('Name')).toBeNull();
  });

  it('a folder that is not there is "Folder not found"', async () => {
    signIn('admin');
    server.use(foldersHandler());
    renderWithApp(routes, { route: '/admin/folders/nope' });
    expect(await screen.findByText('Folder not found')).toBeTruthy();
  });

  it('a member opening /admin/folders/new sees Access denied', async () => {
    signIn('member');
    const asked: string[] = [];
    server.events.on('request:start', ({ request }) => asked.push(new URL(request.url).pathname));
    onTestFinished(() => server.events.removeAllListeners());
    const { queryClient } = renderWithApp(routes, { route: '/admin/folders/new' });
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(screen.queryByLabelText('Slug')).toBeNull();
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    // Only what the shell asks for any member: nothing of the admin page.
    expect(asked.toSorted()).toEqual(['/api/auth/me', '/api/connections', '/api/folders']);
  });
});
