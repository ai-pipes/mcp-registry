import type { ReviewItem } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { formatShortDate } from '@/lib/format.ts';
import { artifactSummary, folderView, reviewItem, versionView } from '../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const EMPTY = 'Nothing waits for your review';
const SEARCH = 'Find by name, author or message';

let ids = 0;
function item(slug: string, artifact = {}, pending = {}): ReviewItem {
  ids += 1;
  return reviewItem({
    artifact: artifactSummary({ slug, name: slug, version: 3, hasPending: true, ...artifact }),
    pending: versionView({
      id: `version-${ids}`,
      number: null,
      state: 'pending',
      baseVersion: 3,
      publishedAt: null,
      ...pending,
    }),
  });
}

function serve(rows: ReviewItem[]) {
  const answer = { rows, broken: false };
  server.use(
    http.get('/api/reviews', () =>
      answer.broken ? errorResponse(500, 'internal') : HttpResponse.json(answer.rows),
    ),
  );
  return answer;
}

const open = (route = '/reviews') => renderWithApp(routes, { route });
const row = async (name: string) =>
  within((await screen.findByRole('link', { name })).closest('li')!);
const names = () =>
  within(screen.getByRole('region', { name: 'Results' }))
    .queryAllByRole('listitem')
    .map((li) => within(li).getAllByRole('link')[0]!.textContent);

describe('ReviewsPage', () => {
  it('says of each version what it is, whose, and what the author says, and links to its review', async () => {
    signIn('member', 'u2');
    const createdAt = '2026-12-05T09:30:00Z';
    serve([
      item(
        'code-reviewer',
        { kind: 'subagent', name: 'Code reviewer', folder: { slug: 'ops', name: 'Operations' } },
        { authorName: 'Boris', message: 'Tighten the prompt', createdAt },
      ),
      item('fresh skill?', { name: 'Fresh', version: null }, { baseVersion: 0 }),
      item('sql-style'),
    ]);
    open();

    const r = await row('Code reviewer');
    expect(r.getByText('Subagent, update of version 3')).toBeTruthy();
    expect(r.getByText('Operations')).toBeTruthy();
    expect(r.getByText('Boris')).toBeTruthy();
    expect(r.getByText(formatShortDate(createdAt))).toBeTruthy();
    expect(r.getByText('Tighten the prompt')).toBeTruthy();
    const to = '/reviews/subagent/code-reviewer';
    expect(r.getAllByRole('link').map((l) => l.getAttribute('href'))).toEqual([to, to]);
    expect(r.getByRole('link', { name: 'Review Code reviewer' }).textContent).toBe('Review');

    const fresh = await row('Fresh');
    expect(fresh.getByText('New skill')).toBeTruthy();
    expect(fresh.getByText('No message')).toBeTruthy();
    expect(fresh.getAllByRole('link')[0]!.getAttribute('href')).toBe(
      '/reviews/skill/fresh%20skill%3F',
    );
    expect((await row('sql-style')).getByText('Update of version 3')).toBeTruthy();
    expect(screen.queryByText('Can only be rejected')).toBeNull();
    expect(screen.getByText('3 versions')).toBeTruthy();
  });

  it('says which can only be rejected, and which the administrator wrote', async () => {
    signIn('admin', 'u1');
    serve([
      item('late', { version: 4 }, { authorId: 'u2', authorName: 'Boris' }),
      item('late-first', { version: 1 }, { baseVersion: 0, authorId: 'u2', authorName: 'Boris' }),
      item('mine', {}, { authorId: 'u1', authorName: 'Anna' }),
    ]);
    open();
    const late = await row('late');
    expect(late.getByText('Can only be rejected')).toBeTruthy();
    expect(late.getByText('Update of version 3')).toBeTruthy();
    expect(late.getByText('Boris')).toBeTruthy();
    const first = await row('late-first');
    expect(first.getByText('Can only be rejected')).toBeTruthy();
    expect(first.getByText('First version')).toBeTruthy();
    const mine = await row('mine');
    expect(mine.getByText('Anna (you)')).toBeTruthy();
    expect(mine.queryByText('Can only be rejected')).toBeNull();
  });

  it('shows hidden characters, and a restored version in the words of the page', async () => {
    signIn('member', 'u2');
    serve([
      item('tricky', {}, { message: 'safe\u202Etext', authorName: 'An\u200Bna' }),
      item('back', {}, { message: 'Rollback to version 1', restoredFrom: 1 }),
    ]);
    open();
    const tricky = await row('tricky');
    expect(tricky.getByText('U+202E').tagName).toBe('MARK');
    expect(tricky.getByText('U+200B').tagName).toBe('MARK');
    const back = await row('back');
    expect(back.getByText('Restored from version 1.')).toBeTruthy();
    expect(back.queryByText(/Rollback/)).toBeNull();
  });

  it('searches and filters, with all of it in the address', async () => {
    signIn('member', 'u2');
    serve([
      item('sql-style', {}, { message: 'Safer joins' }),
      item('handover', { version: null }, { baseVersion: 0, authorName: 'Oleg' }),
      item('helper', { kind: 'subagent', folder: { slug: 'ops', name: 'Operations' } }),
    ]);
    const { user, router } = open();
    await screen.findByRole('link', { name: 'sql-style' });
    const choose = async (filter: string, option: string) => {
      await user.click(screen.getByRole('combobox', { name: filter }));
      await user.click(await screen.findByRole('option', { name: option }));
    };

    await user.type(screen.getByRole('searchbox', { name: SEARCH }), 'oleg');
    expect(names()).toEqual(['handover']);
    expect(router.state.location.search).toBe('?q=oleg');
    await user.click(screen.getByRole('button', { name: 'Clear' }));

    await choose('Folder', 'Operations');
    expect(names()).toEqual(['helper']);
    await choose('Change', 'New');
    expect(names()).toEqual([]);
    expect(router.state.location.search).toBe('?folder=ops&change=new');
    expect(screen.getByRole('heading', { name: 'Nothing found' })).toBeTruthy();
    expect(screen.queryByText(EMPTY)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(names()).toEqual(['sql-style', 'handover', 'helper']);
    await choose('Type', 'Subagents');
    expect(names()).toEqual(['helper']);
  });

  it('shows 20 a page and opens the page of the address', async () => {
    signIn('member', 'u2');
    serve(Array.from({ length: 23 }, (_, i) => item(`skill-${i}`)));
    const { user, router } = open('/reviews?page=2');
    expect(await screen.findByText('21–23 of 23')).toBeTruthy();
    expect(names()).toEqual(['skill-20', 'skill-21', 'skill-22']);
    await user.click(screen.getByRole('button', { name: 'Previous' }));
    expect(names()).toHaveLength(20);
    expect(router.state.location.search).toBe('');
  });

  it('an empty queue says that nothing waits', async () => {
    signIn('member', 'u2');
    serve([]);
    open();
    expect(await screen.findByText(EMPTY)).toBeTruthy();
    expect(screen.queryByRole('searchbox')).toBeNull();
  });

  it('a queue that did not load says so, not that nothing waits, and is asked for again', async () => {
    signIn('member', 'u2');
    const answer = serve([item('sql-style')]);
    answer.broken = true;
    const { user } = open();
    const alert = await screen.findByRole('alert');
    expect(
      within(alert).getByText('The versions that wait for you could not be loaded'),
    ).toBeTruthy();
    expect(screen.queryByText(EMPTY)).toBeNull();
    answer.broken = false;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: 'sql-style' })).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each([
    ['keeps its rows', [item('sql-style')]],
    ['does not say that nothing waits', []],
  ])('a refresh that fails %s', async (_, rows) => {
    signIn('member', 'u2');
    const answer = serve(rows);
    const { queryClient } = open();
    await (rows.length > 0
      ? screen.findByRole('link', { name: 'sql-style' })
      : screen.findByText(EMPTY));
    answer.broken = true;
    await act(() => queryClient.refetchQueries({ queryKey: ['reviews'] }));
    expect(await screen.findByText('This list may be out of date')).toBeTruthy();
    expect(screen.queryByText(EMPTY)).toBeNull();
    expect(names()).toEqual(rows.map(({ artifact }) => artifact.slug));
    if (rows.length === 0) expect(screen.getByText('The earlier list was empty')).toBeTruthy();
  });

  it('the menu offers Reviews between Library and My agents', async () => {
    signIn('member', 'u2');
    serve([]);
    server.use(foldersHandler([folderView({ canReview: true })]));
    open();
    await screen.findByText(EMPTY);
    await waitFor(() => expect(screen.getByRole('link', { name: 'Reviews' })).toBeTruthy());
    const nav = within(screen.getAllByRole('navigation', { name: 'Navigation' })[0]!);
    const links = nav.getAllByRole('link').map((l) => l.textContent);
    expect(links.indexOf('Reviews')).toBe(links.indexOf('Library') + 1);
    expect(links.indexOf('My agents')).toBe(links.indexOf('Reviews') + 1);
  });
});
