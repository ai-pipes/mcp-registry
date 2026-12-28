import type { LocalGroup, UserSummary } from '@mcp/contracts';
import { act, screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, vi } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { GroupsPanel } from './GroupsPanel.tsx';

const local = (name: string, ...ids: string[]): LocalGroup => ({
  id: name,
  name,
  members: ids.map((id) => ({ id, name: id, kind: 'person' })),
  createdAt: '2026-12-01T10:00:00Z',
});
const answer = (groups: LocalGroup[]) =>
  server.use(http.get('/api/groups', () => HttpResponse.json(groups)));
const fail = () => server.use(http.get('/api/groups', () => errorResponse(500, 'internal')));
const SIGNED_IN = { lastLoginAt: '2026-12-22T10:05:00Z' };
function open(
  user: Partial<UserSummary>,
  groups: LocalGroup[],
  props: { known?: boolean; onChange?: () => void } = {},
) {
  answer(groups);
  return renderWithApp(<GroupsPanel user={userSummary(user)} known {...props} />);
}
const refetch = ({ queryClient }: ReturnType<typeof open>) =>
  act(() => queryClient.refetchQueries({ queryKey: queryKeys.groups, exact: true }));
const part = (name: string) => screen.findByRole('group', { name });
const text = async (name: string) => (await part(name)).textContent.replace(name, '');
const links = async (name: string) =>
  within(await part(name))
    .getAllByRole('link')
    .map((a) => [a.textContent, a.getAttribute('href')]);
const PROVIDER = 'From your identity provider';
const OUTSIDE = 'From your provider or the operator';
const GATEWAY = 'Kept by this gateway';

describe('GroupsPanel', () => {
  it('shows the groups by who keeps them, each a link', async () => {
    open({ ...SIGNED_IN, groups: ['developers', 'a&b'] }, [
      local('local:ops', 'u1', 'u2'),
      local('local:other', 'u2'),
    ]);
    await screen.findByRole('link', { name: 'local:ops' });
    expect(screen.getByRole('region', { name: 'Groups' })).toBeTruthy();
    expect(await links(OUTSIDE)).toEqual([
      ['developers', '/admin/groups?group=developers'],
      ['a&b', '/admin/groups?group=a%26b'],
    ]);
    expect(await links(GATEWAY)).toEqual([['local:ops', '/admin/groups?group=local%3Aops']]);
    // There may be no provider: the first administrator has groups of the server's setup.
    expect(screen.queryByText(PROVIDER)).toBeNull();
    expect(screen.getByText('A sign-in through your identity provider updates them.')).toBeTruthy();
  });

  it('says that there are none, and where to add them', async () => {
    open({}, []);
    await screen.findByText('Add them on the Groups page.');
    // Never signed in: there is no sign-in to speak of.
    expect(await text(OUTSIDE)).toBe('None');
    expect(await text(GATEWAY)).toBe('NoneAdd them on the Groups page.');
  });

  it('says what the groups of the gateway give whom the provider manages', async () => {
    const managed = { ...SIGNED_IN, directoryManaged: true, groups: ['developers'] };
    const { unmount } = open(managed, [local('local:ops', 'u1')]);
    expect(
      await screen.findByText(
        'They give no access while the identity provider manages this person.',
      ),
    ).toBeTruthy();
    expect(await links(PROVIDER)).toEqual([['developers', '/admin/groups?group=developers']]);
    expect(screen.getByText('The provider keeps them up to date.')).toBeTruthy();
    expect(screen.queryByText(OUTSIDE)).toBeNull();
    unmount();
    open(managed, []);
    await screen.findByText('None');
    // It would give nothing.
    expect(await text(GATEWAY)).toBe('None');
  });

  it('a service account has groups of its own, which can be changed', async () => {
    const onChange = vi.fn();
    const { user } = open({ kind: 'service', groups: ['developers'] }, [], { onChange });
    await screen.findByText('Add it on the Groups page.');
    expect(await text('Its own')).toBe('developersChange');
    expect(screen.queryByText(OUTSIDE)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Change' }));
    expect(onChange).toHaveBeenCalledOnce();
  });

  it('offers no change without a way to make it', async () => {
    open({ kind: 'service' }, []);
    await screen.findByText('Add it on the Groups page.');
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('shows hidden characters of a group', async () => {
    open({ groups: ['de\u200Bv'] }, []);
    expect((await screen.findByRole('link')).textContent).toBe('deU+200Bv');
  });

  it('without the groups of the gateway shows the others, and tries again', async () => {
    const { user } = open({ groups: ['developers'] }, []);
    fail();
    await screen.findByText('The groups kept by this gateway could not be loaded');
    expect(await text(OUTSIDE)).toBe('developers');
    expect(await text(GATEWAY)).toBe('Not known');
    answer([local('local:ops', 'u1')]);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: 'local:ops' })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Groups' }));
  });

  it('after a refresh that failed does not say that the gateway has none for them', async () => {
    const view = open({}, []);
    await screen.findByText('Add them on the Groups page.');
    fail();
    await refetch(view);
    await screen.findByText('The groups kept by this gateway may be out of date');
    expect(await text(GATEWAY)).toBe('Not known');
    // The others came with the person.
    expect(await text(OUTSIDE)).toBe('None');
  });

  it('after a refresh that failed keeps the groups there were', async () => {
    const view = open({}, [local('local:ops', 'u1')]);
    await screen.findByRole('link', { name: 'local:ops' });
    fail();
    await refetch(view);
    await screen.findByText('The groups kept by this gateway may be out of date');
    expect(await text(GATEWAY)).toBe('local:ops and maybe others');
  });

  it.each([
    [[], 'Not known'],
    [['developers'], 'developers and maybe others'],
  ])('when the account may have changed, %j are not all', async (groups, shown) => {
    open({ groups }, [], { known: false });
    await screen.findByText('None');
    expect(await text(OUTSIDE)).toBe(shown);
    // The provider may manage them by now, and then a group of the gateway gives nothing.
    expect(await text(GATEWAY)).toBe('None');
  });
});
