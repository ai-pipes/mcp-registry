import { screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vite-plus/test';
import { renderWithApp } from '../../test/setup.ts';
import { FilterSelect } from './FilterSelect.tsx';

// The text of an item is a flex container: parts of their own would stand apart.
it('a label with a hidden character is one part of its item', async () => {
  const { user } = renderWithApp(
    <FilterSelect
      label="Server"
      any="All servers"
      value=""
      options={[{ value: 'jira', label: 'Ji\u200bra' }]}
      onChange={() => {}}
    />,
  );
  await user.click(screen.getByRole('combobox', { name: 'Server' }));
  const mark = (await screen.findByRole('option', { name: /^Ji/ })).querySelector('mark')!;
  expect(mark.parentElement?.tagName).toBe('SPAN');
  expect(mark.parentElement?.textContent).toBe('JiU+200Bra');
});

it.each(['a click', 'Enter'])('the choice that is already made is no change, by %s', async (by) => {
  const onChange = vi.fn<(value: string) => void>();
  const { user } = renderWithApp(
    <FilterSelect
      label="Server"
      any="All servers"
      value="jira"
      options={[
        { value: 'jira', label: 'Jira' },
        { value: 'wiki', label: 'Wiki' },
      ]}
      onChange={onChange}
    />,
  );
  const select = screen.getByRole('combobox', { name: 'Server' });
  const choose = async (name: string) => {
    await user.click(select);
    const option = await screen.findByRole('option', { name });
    // The keys go to the choice that is made, once the list has moved the focus there.
    const chosen = screen.getByRole('option', { selected: true });
    await waitFor(() => expect(document.activeElement).toBe(chosen));
    if (by === 'Enter') await user.keyboard(name === 'Wiki' ? '{ArrowDown}{Enter}' : '{Enter}');
    else await user.click(option);
    await waitFor(() => expect(screen.queryByRole('option')).toBeNull());
  };
  await choose('Jira');
  expect(onChange).not.toHaveBeenCalled();
  await choose('Wiki');
  expect(onChange.mock.calls).toEqual([['wiki']]);
});
