import { FolderPolicy, type FolderView, type UserSummary } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { folderView } from '../../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { routes } from '@/app/routes.tsx';

const ANNA = '11111111-1111-4111-8111-111111111111';
const anna: UserSummary = {
  id: ANNA,
  name: 'Anna',
  email: null,
  role: 'member',
  groups: [],
  disabled: false,
  createdAt: '2026-10-01T10:00:00Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
  kind: 'person',
  sub: 'anna',
};

const openPolicy: FolderView['policy'] = {
  visibility: { kind: 'all' },
  publishers: { kind: 'all' },
  review: 'none',
};

function ops(overrides: Partial<FolderView> = {}): FolderView {
  return folderView({
    slug: 'ops',
    name: 'Ops',
    description: 'Operations skills',
    policy: openPolicy,
    ownPolicy: false,
    ...overrides,
  });
}

/** The fieldsets' lookups: known groups and people (F7). */
function accessStubs() {
  return [
    http.get('/api/groups/known', () => HttpResponse.json(['eng', 'qa'])),
    http.get('/api/users', () => HttpResponse.json([anna])),
  ];
}

const fieldset = (name: string) => within(screen.getByRole('group', { name }));

describe('PolicyEditor', () => {
  it('shows the effective policy of a folder with its own policy and saves changes', async () => {
    signIn('admin');
    const folder = ops({
      ownPolicy: true,
      review: 'required',
      policy: {
        visibility: { kind: 'groups', groups: ['eng'] },
        publishers: { kind: 'all' },
        review: 'required',
        reviewers: { kind: 'groups', groups: ['qa'] },
      },
    });
    let body: unknown;
    server.use(
      ...accessStubs(),
      foldersHandler([folderView(), folder]),
      http.put('/api/folders/ops/policy', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json(ops({ ownPolicy: true, policy: FolderPolicy.parse(body) }));
      }),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await screen.findByRole('heading', { name: 'Policy' });
    expect(screen.queryByText('Default policy (open)')).toBeNull();
    expect(
      fieldset('Visibility')
        .getByRole('radio', { name: 'Groups and people only' })
        .getAttribute('aria-checked'),
    ).toBe('true');
    expect(fieldset('Visibility').getByText('eng')).toBeTruthy();
    expect(fieldset('Reviewers').getByText('qa')).toBeTruthy();
    expect(
      fieldset('Review')
        .getByRole('radio', { name: 'Review required' })
        .getAttribute('aria-checked'),
    ).toBe('true');

    await user.click(fieldset('Review').getByRole('radio', { name: 'No review' }));
    expect(screen.queryByRole('group', { name: 'Reviewers' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Save policy' }));
    expect(await screen.findByText('Policy saved')).toBeTruthy();
    expect(body).toEqual({
      visibility: { kind: 'groups', groups: ['eng'] },
      publishers: { kind: 'all' },
      review: 'none',
    });
  });

  it('a folder on the default policy shows "Default policy (open)" and no reset button', async () => {
    signIn('admin');
    server.use(foldersHandler([folderView(), ops()]));
    renderWithApp(routes, { route: '/admin/folders/ops' });
    expect(await screen.findByText('Default policy (open)')).toBeTruthy();
    expect(
      fieldset('Visibility').getByRole('radio', { name: 'Everyone' }).getAttribute('aria-checked'),
    ).toBe('true');
    expect(screen.queryByRole('button', { name: 'Use the default policy' })).toBeNull();
  });

  it('warns while visibility is narrowed and publishers stay everyone', async () => {
    signIn('admin');
    server.use(...accessStubs(), foldersHandler([folderView(), ops()]));
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await screen.findByRole('heading', { name: 'Policy' });
    const text = /Everyone who sees this folder can publish into it/;
    expect(screen.queryByText(text)).toBeNull();
    await user.click(fieldset('Visibility').getByRole('radio', { name: 'Groups and people only' }));
    expect(screen.getByText(text)).toBeTruthy();
    await user.click(fieldset('Publishers').getByRole('radio', { name: 'Groups and people only' }));
    expect(screen.queryByText(text)).toBeNull();
  });

  it('the options are chosen by their text', async () => {
    signIn('admin');
    server.use(...accessStubs(), foldersHandler([folderView(), ops()]));
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await screen.findByRole('heading', { name: 'Policy' });
    await user.click(fieldset('Review').getByText('Review required'));
    expect(
      fieldset('Review')
        .getByRole('radio', { name: 'Review required' })
        .getAttribute('aria-checked'),
    ).toBe('true');
    await user.click(fieldset('Visibility').getByText('Groups and people only'));
    expect(
      fieldset('Visibility')
        .getByRole('radio', { name: 'Groups and people only' })
        .getAttribute('aria-checked'),
    ).toBe('true');
  });

  it('switching review on asks for reviewers: nobody reviews until chosen', async () => {
    signIn('admin');
    server.use(...accessStubs(), foldersHandler([folderView(), ops()])); // no PUT handler
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await user.click(await screen.findByRole('radio', { name: 'Review required' }));
    expect(screen.getByText(/one of the reviewers approves/)).toBeTruthy();
    expect(
      fieldset('Reviewers')
        .getByRole('radio', { name: 'Groups and people only' })
        .getAttribute('aria-checked'),
    ).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Save policy' }));
    expect(
      await fieldset('Reviewers').findByText('List at least one group or person'),
    ).toBeTruthy();
    expect(
      fieldset('Reviewers').getByRole('combobox', { name: 'Groups' }).getAttribute('aria-invalid'),
    ).toBe('true');
  });

  it('reset asks and sends DELETE', async () => {
    signIn('admin');
    let deleted = false;
    server.use(
      ...accessStubs(),
      foldersHandler([
        folderView(),
        ops({
          ownPolicy: true,
          policy: { ...openPolicy, visibility: { kind: 'groups', groups: ['eng'] } },
        }),
      ]),
      http.delete('/api/folders/ops/policy', () => {
        deleted = true;
        server.use(foldersHandler([folderView(), ops()]));
        return HttpResponse.json(ops());
      }),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await user.click(await screen.findByRole('button', { name: 'Use the default policy' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(deleted).toBe(false);
    await user.click(within(dialog).getByRole('button', { name: 'Use the default policy' }));
    expect(await screen.findByText('Default policy restored')).toBeTruthy();
    expect(deleted).toBe(true);
    expect(await screen.findByText('Default policy (open)')).toBeTruthy();
    expect(
      fieldset('Visibility').getByRole('radio', { name: 'Everyone' }).getAttribute('aria-checked'),
    ).toBe('true');
  });

  it("an unknown user shows under that access's people field", async () => {
    signIn('admin');
    server.use(
      ...accessStubs(),
      foldersHandler([
        folderView(),
        ops({
          ownPolicy: true,
          policy: { ...openPolicy, publishers: { kind: 'groups', groups: [], users: [ANNA] } },
        }),
      ]),
      http.put('/api/folders/ops/policy', () =>
        errorResponse(422, 'invalid_access', `unknown user ${ANNA}`),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await user.click(await screen.findByRole('button', { name: 'Save policy' }));
    const people = fieldset('Publishers').getByRole('combobox', { name: 'People' });
    await waitFor(() => expect(people.getAttribute('aria-invalid')).toBe('true'));
    expect(fieldset('Publishers').getByText(`unknown user ${ANNA}`)).toBeTruthy();
    expect(
      screen.queryByRole('group', { name: 'Visibility' })?.querySelector('[aria-invalid="true"]'),
    ).toBeNull();
  });

  it('a "visibility.groups: …" refusal shows under the visibility groups field', async () => {
    signIn('admin');
    server.use(
      ...accessStubs(),
      foldersHandler([
        folderView(),
        ops({
          ownPolicy: true,
          policy: { ...openPolicy, visibility: { kind: 'groups', groups: ['eng'] } },
        }),
      ]),
      http.put('/api/folders/ops/policy', () =>
        errorResponse(422, 'invalid_request', 'visibility.groups.0: must be 1-200 characters'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await user.click(await screen.findByRole('button', { name: 'Save policy' }));
    expect(await fieldset('Visibility').findByText('must be 1-200 characters')).toBeTruthy();
  });

  it('any other refusal is a form alert', async () => {
    signIn('admin');
    server.use(
      foldersHandler([folderView(), ops({ ownPolicy: true })]),
      http.put('/api/folders/ops/policy', () =>
        errorResponse(403, 'forbidden', 'only administrators can change folder policies'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/ops' });
    await user.click(await screen.findByRole('button', { name: 'Save policy' }));
    expect(await screen.findByText('only administrators can change folder policies')).toBeTruthy();
  });
});
