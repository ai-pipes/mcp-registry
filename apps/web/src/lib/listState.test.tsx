import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { ListFilters } from '@/components/ListFilters.tsx';
import { renderWithApp } from '../../test/setup.ts';
import { PAGE_SIZE, paginate, useListState } from './listState.ts';

const STATES = ['working', 'failed'];

/** A list page: the real filters above, the state as text and plain buttons below. */
function Probe() {
  const list = useListState({ state: STATES, auth: ['none'] });
  return (
    <>
      <ListFilters
        search={{ label: 'Find a server', value: list.q, onChange: list.setQ }}
        filters={[]}
        active={list.active}
        onClear={list.clear}
      />
      <output>{JSON.stringify([list.q, list.filters, list.page, list.active])}</output>
      <button onClick={() => list.setFilter('state', 'failed')}>failed</button>
      <button onClick={() => list.setFilter('state', '')}>any state</button>
      <button onClick={() => list.setFilter('auth', 'none')}>no sign-in</button>
      <button onClick={() => list.submitQ('sent')}>search</button>
      <button onClick={() => list.clear('state')}>clear but state</button>
      <button onClick={() => list.setPage(1)}>page 1</button>
      <button onClick={() => list.setPage(3)}>page 3</button>
    </>
  );
}

function renderList(search = '') {
  const app = renderWithApp(<Probe />, { route: `/list${search}` });
  const click = (name: string) => app.user.click(screen.getByRole('button', { name }));
  const address = () => app.router.state.location.search;
  const back = () => act(() => app.router.navigate(-1));
  return { ...app, click, address, back };
}

const field = () => screen.getByRole<HTMLInputElement>('searchbox', { name: 'Find a server' });
const state = () => JSON.parse(screen.getByRole('status').textContent) as unknown;

describe('useListState', () => {
  it('reads the search, the filters and the page from the address', () => {
    renderList('?q=git&state=failed&page=2');
    expect(state()).toEqual(['git', { state: 'failed', auth: '' }, 2, true]);
    expect(field().value).toBe('git');
  });

  it('ignores a filter value it does not know', () => {
    renderList('?state=bogus&page=abc');
    expect(state()).toEqual(['', { state: '', auth: '' }, 1, false]);
  });

  it.each(['abc', '-1', '0', '1.5', '', '1e3', 'Infinity'])('reads page=%s as page 1', (page) => {
    renderList(`?page=${page}`);
    expect(state()).toEqual(['', { state: '', auth: '' }, 1, false]);
  });

  it('a search made at once can be undone by Back, and begins at the first page', async () => {
    const { click, address, back } = renderList('?q=git&page=2');
    await click('search');
    expect(address()).toBe('?q=sent');
    await back();
    expect(address()).toBe('?q=git&page=2');
  });

  it('clears all but a filter that is not on the page', async () => {
    const { click, address } = renderList('?q=git&state=failed&auth=none&page=2');
    await click('clear but state');
    expect(address()).toBe('?state=failed');
  });

  it('does not count a search of spaces as a search', () => {
    renderList('?q=+');
    expect(state()).toEqual([' ', { state: '', auth: '' }, 1, false]);
  });

  it('returns to page 1 on a new filter and keeps the parameters of others', async () => {
    const { click, address } = renderList('?other=1&page=2');
    await click('failed');
    expect(address()).toBe('?other=1&state=failed');
    await click('any state');
    expect(address()).toBe('?other=1');
  });

  it('returns to page 1 on a new search', async () => {
    const { user, address } = renderList('?page=2&state=failed');
    await user.type(field(), 'x');
    expect(address()).toBe('?state=failed&q=x');
    await user.clear(field());
    expect(address()).toBe('?state=failed');
  });

  it('writes the page, but not page 1', async () => {
    const { click, address } = renderList('?q=git');
    await click('page 3');
    expect(address()).toBe('?q=git&page=3');
    await click('page 1');
    expect(address()).toBe('?q=git');
  });

  it('keeps every letter typed in a row', async () => {
    const { user, address } = renderList();
    await user.type(field(), 'gitlab');
    expect(field().value).toBe('gitlab');
    expect(address()).toBe('?q=gitlab');
  });

  // Inside one act() React shows none of the router's changes, as on a slow device.
  it('keeps every letter, and a filter, when the router lags behind', async () => {
    const { address } = renderList('?page=2');
    act(() => {
      for (const text of ['g', 'gi', 'git', 'gi', 'g', 'gi']) {
        fireEvent.change(field(), { target: { value: text } });
        expect(field().value).toBe(text);
      }
      fireEvent.click(screen.getByRole('button', { name: 'failed' }));
      fireEvent.click(screen.getByRole('button', { name: 'no sign-in' }));
      expect(field().value).toBe('gi');
    });
    expect(field().value).toBe('gi');
    expect(address()).toBe('?q=gi&state=failed&auth=none');
    await waitFor(() =>
      expect(state()).toEqual(['gi', { state: 'failed', auth: 'none' }, 1, true]),
    );
  });

  it('clears a search the router has not applied yet', () => {
    const { address } = renderList('?other=1');
    act(() => {
      fireEvent.change(field(), { target: { value: 'git' } });
      fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
    });
    expect(field().value).toBe('');
    expect(address()).toBe('?other=1');
    expect(state()).toEqual(['', { state: '', auth: '' }, 1, false]);
  });

  it('leaves the address alone once the router has gone to another page', () => {
    const { router } = renderList();
    act(() => {
      void router.navigate('/other');
      fireEvent.change(field(), { target: { value: 'git' } });
    });
    expect(router.state.location).toMatchObject({ pathname: '/other', search: '' });
  });

  it('leaves the caret in the middle of a word', async () => {
    const { user, address } = renderList('?q=gilab');
    await user.type(field(), 't', { initialSelectionStart: 2, initialSelectionEnd: 2 });
    expect(field().value).toBe('gitlab');
    expect(field().selectionStart).toBe(3);
    await user.keyboard('x');
    expect(field().value).toBe('gitxlab');
    expect(field().selectionStart).toBe(4);
    expect(address()).toBe('?q=gitxlab');
  });

  it('goes back filter by filter, not letter by letter', async () => {
    const { user, click, address, back } = renderList('?state=working');
    await user.type(field(), 'git');
    await click('failed');
    await click('page 3');
    await back();
    expect(address()).toBe('?state=failed&q=git');
    await back();
    expect(address()).toBe('?state=working&q=git');
    expect(state()).toEqual(['git', { state: 'working', auth: '' }, 1, true]);
  });

  it('goes forward again', async () => {
    const { user, router, click, address, back } = renderList();
    await user.type(field(), 'git');
    await click('Clear');
    await click('failed');
    await back();
    await back();
    expect(field().value).toBe('git');
    await act(() => router.navigate(1));
    expect(field().value).toBe('');
    await act(() => router.navigate(1));
    expect(address()).toBe('?state=failed');
    expect(state()).toEqual(['', { state: 'failed', auth: '' }, 1, true]);
  });

  it('does not add to the history when nothing changes', async () => {
    const { click, address, back } = renderList('?q=git');
    await click('failed');
    await click('failed');
    await back();
    expect(address()).toBe('?q=git');
  });

  it('moves the search field along with the address', async () => {
    const { user, router, back, address } = renderList('?q=git');
    await act(() => router.navigate('/list?q=jira'));
    expect(field().value).toBe('jira');
    await user.type(field(), 'x');
    await back();
    expect(field().value).toBe('git');
    await user.type(field(), 'ea');
    expect(field().value).toBe('gitea');
    expect(address()).toBe('?q=gitea');
  });

  it('clears the search and the filters at once', async () => {
    const { click, address, back } = renderList('?q=git&state=failed&auth=none&page=2&other=1');
    await click('Clear');
    expect(address()).toBe('?other=1');
    expect(field().value).toBe('');
    await back();
    expect(field().value).toBe('git');
  });

  it('scrolls to the top for another page only', async () => {
    const { user, router, click } = renderList();
    const navigate = vi.spyOn(router, 'navigate');
    await user.type(field(), 'g');
    await click('failed');
    await click('page 3');
    await click('Clear');
    expect(navigate.mock.calls.map(([, options]) => options)).toMatchObject([
      { preventScrollReset: true },
      { preventScrollReset: true },
      { preventScrollReset: false },
      { preventScrollReset: true },
    ]);
  });
});

describe('paginate', () => {
  const rows = Array.from({ length: 34 }, (_, i) => i + 1);

  it('cuts one page', () => {
    expect(PAGE_SIZE).toBe(20);
    expect(paginate(rows, 1)).toEqual({
      rows: rows.slice(0, 20),
      page: 1,
      pages: 2,
      from: 1,
      to: 20,
      total: 34,
    });
    expect(paginate(rows, 2, 10)).toMatchObject({ page: 2, pages: 4, from: 11, to: 20 });
  });

  it('shows the last page instead of one past the end', () => {
    expect(paginate(rows, 99)).toEqual({
      rows: rows.slice(20),
      page: 2,
      pages: 2,
      from: 21,
      to: 34,
      total: 34,
    });
  });

  it('has one page, not two, when the rows just fit', () => {
    expect(paginate(rows.slice(0, 20), 2)).toMatchObject({ page: 1, pages: 1, from: 1, to: 20 });
  });

  it('has one empty page for no rows', () => {
    expect(paginate([], 1)).toEqual({ rows: [], page: 1, pages: 1, from: 0, to: 0, total: 0 });
  });
});
