import { screen } from '@testing-library/react';
import { expect, it } from 'vite-plus/test';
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
