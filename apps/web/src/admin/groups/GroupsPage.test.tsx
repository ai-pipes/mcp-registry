import type { LocalGroup, UserSummary } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { GroupsPage } from './GroupsPage.tsx';

const base = {
  email: null,
  role: 'member',
  disabled: false,
  createdAt: '2026-10-01T10:00:00Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
} as const;

const anna: UserSummary = {
  ...base,
  id: 'u1',
  name: 'Anna',
  groups: [],
  kind: 'person',
  sub: 'anna',
};
const boris: UserSummary = {
  ...base,
  id: 'u2',
  name: 'Boris',
  groups: [],
  kind: 'person',
  sub: 'boris',
};
const bot: UserSummary = {
  ...base,
  id: 's1',
  name: 'CI Bot',
  groups: [],
  kind: 'service',
  sub: 'svc-ci-bot',
};

const ops: LocalGroup = {
  id: 'g1',
  name: 'local:ops',
  members: [{ id: 'u1', name: 'Anna', kind: 'person' }],
  createdAt: '2026-12-01T10:00:00Z',
};

function renderPage(groups: LocalGroup[] = [ops]) {
  server.use(
    http.get('/api/groups', () => HttpResponse.json(groups)),
    http.get('/api/users', () => HttpResponse.json([anna, boris, bot])),
  );
  return renderWithApp(<GroupsPage />, { route: '/admin/groups' });
}

describe('GroupsPage', () => {
  it('lists the groups with their members', async () => {
    renderPage([ops, { ...ops, id: 'g2', name: 'local:dev', members: [] }]);
    const row = (await screen.findByText('local:ops')).closest('tr')!;
    expect(within(row).getByText('Anna')).toBeTruthy();
    const empty = screen.getByText('local:dev').closest('tr')!;
    expect(within(empty).getByText('No members')).toBeTruthy();
  });

  it('says so when there is no group', async () => {
    renderPage([]);
    expect(await screen.findByText('No local groups yet')).toBeTruthy();
  });

  it('creating a group sends its name', async () => {
    let body: unknown;
    server.use(
      http.post('/api/groups', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ ...ops, id: 'g3', members: [] }, { status: 201 });
      }),
    );
    const { user } = renderPage([]);
    await user.click(await screen.findByRole('button', { name: 'New group' }));
    await user.type(screen.getByLabelText('Name'), ' local:ops ');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(body).toEqual({ name: 'local:ops' }));
    expect(await screen.findByText('Group created')).toBeTruthy();
  });

  it('a refused name (422) is shown under the field', async () => {
    const text = 'group name must be local:<lowercase-words-with-dashes>';
    server.use(http.post('/api/groups', () => errorResponse(422, 'invalid_input', text)));
    const { user } = renderPage([]);
    await user.click(await screen.findByRole('button', { name: 'New group' }));
    const name = screen.getByLabelText('Name');
    await user.type(name, 'Ops Team');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    const describedBy = name.getAttribute('aria-describedby')!.split(' ');
    expect(describedBy.map((id) => document.getElementById(id)?.textContent)).toContain(text);
  });

  it('a taken name (409) is shown under the field', async () => {
    const text = 'a group named "local:ops" already exists';
    server.use(http.post('/api/groups', () => errorResponse(409, 'group_exists', text)));
    const { user } = renderPage();
    await user.click(await screen.findByRole('button', { name: 'New group' }));
    const name = screen.getByLabelText('Name');
    await user.type(name, 'local:ops');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(await screen.findByText(text)).toBeTruthy();
    expect(name.getAttribute('aria-invalid')).toBe('true');
  });

  it('an empty name is refused before sending', async () => {
    const { user } = renderPage([]);
    await user.click(await screen.findByRole('button', { name: 'New group' }));
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(screen.getByText('Enter a name')).toBeTruthy();
  });

  it('the member editor sends the whole list: the members kept and the ones picked', async () => {
    let body: unknown;
    server.use(
      http.put('/api/groups/g1/members', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderPage();
    const row = (await screen.findByText('local:ops')).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Members' }));
    const dialog = await screen.findByRole('dialog', { name: 'Members of local:ops' });
    // Anna is already a member: shown as a chip.
    expect(within(dialog).getByText('Anna')).toBeTruthy();
    await user.type(within(dialog).getByRole('combobox', { name: 'Members' }), 'CI');
    await user.click(await screen.findByRole('option', { name: /CI Bot/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Save members' }));
    await waitFor(() => expect(body).toEqual({ userIds: ['u1', 's1'] }));
    expect(await screen.findByText('Members saved')).toBeTruthy();
  });

  it('a member removed in the editor is left out of the list sent', async () => {
    let body: unknown;
    server.use(
      http.put('/api/groups/g1/members', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderPage();
    const row = (await screen.findByText('local:ops')).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Members' }));
    const dialog = await screen.findByRole('dialog', { name: 'Members of local:ops' });
    await user.click(within(dialog).getByRole('button', { name: 'Remove Anna' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save members' }));
    await waitFor(() => expect(body).toEqual({ userIds: [] }));
  });

  it('deletes a group after confirmation', async () => {
    let deleted = false;
    server.use(
      http.delete('/api/groups/g1', () => {
        deleted = true;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderPage();
    const row = (await screen.findByText('local:ops')).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Delete' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Delete group "local:ops"?')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(deleted).toBe(true));
    expect(await screen.findByText('Group deleted')).toBeTruthy();
  });
});
