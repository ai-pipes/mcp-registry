import { screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { renderWithApp } from '../../../test/setup.ts';
import { FilterCombobox, type FilterComboboxProps } from './FilterCombobox.tsx';

const ACTIONS: FilterComboboxProps['options'] = [
  { value: 'changes', label: 'All changes' },
  { value: 'server.create', label: 'Added a server', group: 'Servers', keywords: 'server.create' },
  { value: 'server.sync', label: 'Tools updated', group: 'Servers', keywords: 'server.sync' },
  { value: 'user.block', label: 'Blocked a person', group: 'People', keywords: 'user.block' },
];

function renderFilter({
  initial = '',
  custom,
}: { initial?: string; custom?: FilterComboboxProps['custom'] } = {}) {
  const onChange = vi.fn<(value: string) => void>();
  function Page() {
    const [value, setValue] = useState(initial);
    return (
      <FilterCombobox
        label="What"
        any="All records"
        value={value}
        options={ACTIONS}
        custom={custom}
        onChange={(v) => {
          onChange(v);
          setValue(v);
        }}
      />
    );
  }
  return { ...renderWithApp(<Page />), onChange };
}

const trigger = () => screen.getByRole('combobox', { name: 'What' });
const search = () => screen.findByRole('combobox', { name: 'Search' });
const options = () => screen.getAllByRole('option').map((o) => o.textContent);

describe('FilterCombobox', () => {
  it('shows "any" first, then the choices under their groups', async () => {
    const { user } = renderFilter();
    expect(trigger().textContent).toBe('All records');
    await user.click(trigger());
    await search();
    expect(options()).toEqual([
      'All records',
      'All changes',
      'Added a server',
      'Tools updated',
      'Blocked a person',
    ]);
    const servers = within(screen.getByRole('group', { name: 'Servers' }));
    expect(servers.getAllByRole('option')).toHaveLength(2);
  });

  it('finds by the words and by the keywords, and gives the value', async () => {
    const { user, onChange } = renderFilter();
    await user.click(trigger());
    await user.type(await search(), 'BLOCKED');
    await waitFor(() => expect(options()).toEqual(['Blocked a person']));
    await user.clear(await search());
    await user.type(await search(), ' server.s ');
    await waitFor(() => expect(options()).toEqual(['Tools updated']));
    await user.keyboard('{Enter}');
    expect(onChange.mock.calls).toEqual([['server.sync']]);
    expect(trigger().textContent).toBe('Tools updated');
    // The next search starts from nothing.
    await waitFor(() => expect(screen.queryByRole('option')).toBeNull());
    await user.click(trigger());
    expect(await search()).toHaveProperty('value', '');
    expect(options()).toHaveLength(5);
  });

  it('marks the choice and goes back to "any" with an empty value', async () => {
    const { user, onChange } = renderFilter({ initial: 'user.block' });
    await user.click(trigger());
    await search();
    expect(screen.getByRole('option', { selected: true }).textContent).toBe('Blocked a person');
    await user.click(screen.getByRole('option', { name: 'All records' }));
    expect(onChange.mock.calls).toEqual([['']]);
  });

  it('says that nothing is found', async () => {
    const { user } = renderFilter();
    await user.click(trigger());
    await user.type(await search(), 'zzz');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(screen.queryByRole('option')).toBeNull();
  });

  it('keeps a value that the list does not have', async () => {
    const { user } = renderFilter({ initial: 'gone.action' });
    expect(trigger().textContent).toBe('gone.action');
    await user.click(trigger());
    await search();
    expect(screen.getByRole('option', { selected: true }).textContent).toBe('gone.action');
  });

  it('offers what is typed when `custom` takes it, but not what the list has', async () => {
    const custom = vi.fn((typed: string) =>
      typed.includes('.') ? { value: typed, label: 'Another action' } : null,
    );
    const { user, onChange } = renderFilter({ custom });
    await user.click(trigger());
    await user.type(await search(), 'server.create');
    await waitFor(() => expect(options()).toEqual(['Added a server']));
    await user.type(await search(), 'd ');
    await waitFor(() => expect(options()).toEqual(['Another action']));
    await user.click(screen.getByRole('option'));
    expect(onChange.mock.calls).toEqual([['server.created']]);
    expect(trigger().textContent).toBe('Another action');
    expect(custom).not.toHaveBeenCalledWith('');
  });
});
