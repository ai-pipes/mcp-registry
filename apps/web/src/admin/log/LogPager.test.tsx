import { screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vite-plus/test';
import { renderWithApp } from '../../../test/setup.ts';
import { LogPager } from './LogPager.tsx';

function Log({ pages, count }: { pages: number; count: number }) {
  const [page, setPage] = useState(1);
  return (
    <LogPager
      page={page}
      count={count}
      hasOlder={page < pages}
      onNewer={() => setPage(page - 1)}
      onOlder={() => setPage(page + 1)}
    />
  );
}

const button = (name: string) => screen.getByRole('button', { name });
const isDisabled = (name: string) => button(name).getAttribute('aria-disabled') === 'true';

describe('LogPager', () => {
  it.each([
    [18, '18 records'],
    [1, '1 record'],
  ])('one page of %i says how many there are', (count, text) => {
    renderWithApp(<Log pages={1} count={count} />);
    expect(screen.getByRole('status').textContent).toBe(text);
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('says that there is nothing, but only to a screen reader', () => {
    renderWithApp(<Log pages={1} count={0} />);
    expect(screen.getByRole('status').textContent).toBe('0 records');
    expect(screen.getByRole('status').closest('.sr-only')).toBeTruthy();
  });

  it('turns pages, and the focus stays on a button that goes off', async () => {
    const { user } = renderWithApp(<Log pages={2} count={50} />);
    expect(screen.getByRole('status').textContent).toBe('Page 1');
    expect([isDisabled('Newer'), isDisabled('Older')]).toEqual([true, false]);
    await user.click(button('Older'));
    expect(screen.getByRole('status').textContent).toBe('Page 2');
    expect([isDisabled('Newer'), isDisabled('Older')]).toEqual([false, true]);
    expect(document.activeElement).toBe(button('Older'));
    await user.click(button('Newer'));
    expect(screen.getByRole('status').textContent).toBe('Page 1');
    expect(document.activeElement).toBe(button('Newer'));
  });
});
