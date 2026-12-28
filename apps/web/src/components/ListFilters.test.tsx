import { act, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { useListState } from '@/lib/listState.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ListFilters } from './ListFilters.tsx';

function renderFilters({ state = '', active = false } = {}) {
  const onSearch = vi.fn();
  const onState = vi.fn();
  const onClear = vi.fn();
  const app = renderWithApp(
    <ListFilters
      search={{ label: 'Find a server', value: '', onChange: onSearch }}
      filters={[
        {
          name: 'state',
          label: 'State',
          any: 'Any state',
          value: state,
          options: [
            { value: 'working', label: 'Working' },
            { value: 'failed', label: 'Tool update failed' },
          ],
          onChange: onState,
        },
      ]}
      active={active}
      onClear={onClear}
    />,
  );
  return { ...app, onSearch, onState, onClear };
}

const select = () => screen.getByRole('combobox', { name: 'State' });

describe('ListFilters', () => {
  it('has a named search field', async () => {
    const { user, onSearch } = renderFilters();
    await user.type(screen.getByRole('searchbox', { name: 'Find a server' }), 'g');
    expect(onSearch).toHaveBeenCalledWith('g');
  });

  it('has a named list for each filter, "any" first', async () => {
    const { user, onState } = renderFilters();
    expect(within(select()).getByText('Any state')).toBeTruthy();
    await user.click(select());
    const options = within(await screen.findByRole('listbox')).getAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual([
      'Any state',
      'Working',
      'Tool update failed',
    ]);
    await user.click(screen.getByRole('option', { name: 'Tool update failed' }));
    expect(onState).toHaveBeenCalledWith('failed');
  });

  it('shows the chosen value and gives an empty one for "any"', async () => {
    const { user, onState } = renderFilters({ state: 'failed', active: true });
    expect(within(select()).getByText('Tool update failed')).toBeTruthy();
    await user.click(select());
    await user.click(await screen.findByRole('option', { name: 'Any state' }));
    expect(onState).toHaveBeenCalledWith('');
  });

  it('offers Clear only when something is searched or filtered', async () => {
    const { user, onClear, unmount } = renderFilters({ active: true });
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(onClear).toHaveBeenCalledOnce();
    // The button goes away with the filters, so the focus must not stay on it; in the search field
    // it would open the keyboard of a phone.
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Search and filters' }));
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('searchbox'));
    unmount();
    renderFilters();
    expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
  });

  it('needs no search, and takes other filters before Clear', async () => {
    const { user } = renderWithApp(
      <ListFilters filters={[]} active onClear={vi.fn()}>
        <button type="button">Dates</button>
      </ListFilters>,
    );
    expect(screen.queryByRole('searchbox')).toBeNull();
    const buttons = within(screen.getByRole('group')).getAllByRole('button');
    expect(buttons.map((b) => b.textContent)).toEqual(['Dates', 'Clear']);
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Search and filters' }));
  });
});

/** A search that is made with a button, over the address as on a page. */
function Submitted() {
  const list = useListState({ state: ['failed'] });
  return (
    <ListFilters
      search={{
        label: 'Describe it',
        value: list.q,
        onChange: list.submitQ,
        submit: 'Search',
        maxLength: 500,
      }}
      filters={[]}
      active={list.active}
      onClear={() => list.clear()}
    />
  );
}

const open = (route = '/list') => {
  const app = renderWithApp(<Submitted />, { route });
  return { ...app, address: () => app.router.state.location.search };
};
const field = () => screen.getByRole<HTMLInputElement>('searchbox', { name: 'Describe it' });
const press = () => screen.getByRole('button', { name: 'Search' });

describe('ListFilters with a button for the search', () => {
  it('searches by Enter and by the button, not by every letter', async () => {
    const { user, address } = open();
    await user.type(field(), 'review');
    expect(field().value).toBe('review');
    expect(address()).toBe('');
    await user.keyboard('{Enter}');
    expect(address()).toBe('?q=review');
    await user.type(field(), ' code');
    expect(address()).toBe('?q=review');
    await user.click(press());
    expect(address()).toBe('?q=review+code');
    expect(field().value).toBe('review code');
  });

  it('Back returns the search before with its text', async () => {
    const { user, address, router } = open();
    await user.type(field(), 'one{Enter}');
    await user.clear(field());
    await user.type(field(), 'two{Enter}');
    await user.type(field(), ' not searched');
    await act(() => router.navigate(-1));
    expect(address()).toBe('?q=one');
    expect(field().value).toBe('one');
    await act(() => router.navigate(-1));
    expect(address()).toBe('');
    expect(field().value).toBe('');
  });

  it('Clear also takes what is typed and not searched', async () => {
    const { user, address } = open('/list?q=one');
    await user.type(field(), ' two');
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(address()).toBe('');
    expect(field().value).toBe('');
  });

  it('Clear takes the text when only a filter was on', async () => {
    const { user, address } = open('/list?state=failed');
    await user.type(field(), 'two');
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(address()).toBe('');
    expect(field().value).toBe('');
  });

  it('takes no more than the search can', () => {
    open();
    expect(field().maxLength).toBe(500);
  });
});
