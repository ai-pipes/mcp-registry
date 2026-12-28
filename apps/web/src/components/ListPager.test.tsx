import { screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { paginate } from '@/lib/listState.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ListPager } from './ListPager.tsx';

const noun = (n: number) => (n === 1 ? 'server' : 'servers');

function Pager({ total, onPage }: { total: number; onPage: (n: number) => void }) {
  const [page, setPage] = useState(1);
  const { rows: _, ...paged } = paginate(Array.from({ length: total }), page);
  return (
    <ListPager
      {...paged}
      noun={noun}
      onPage={(n) => {
        onPage(n);
        setPage(n);
      }}
    />
  );
}

function renderPager(total: number) {
  const onPage = vi.fn();
  return { ...renderWithApp(<Pager total={total} onPage={onPage} />), onPage };
}

const button = (name: string) => screen.getByRole('button', { name });
const isDisabled = (name: string) => button(name).getAttribute('aria-disabled') === 'true';

describe('ListPager', () => {
  it('writes large numbers with a separator', () => {
    renderPager(1204);
    expect(screen.getByRole('status').textContent).toBe('1–20 of 1,204');
  });

  it.each([
    [6, '6 servers'],
    [1, '1 server'],
    [20, '20 servers'],
  ])('shows only the count when everything fits: %i', (total, text) => {
    renderPager(total);
    expect(screen.getByRole('status').textContent).toBe(text);
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('says that there is nothing, but only to a screen reader', () => {
    renderPager(0);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('0 servers');
    expect(status.closest('.sr-only')).toBeTruthy();
  });

  it('says something else than nothing when the page cannot tell', () => {
    const { rows: _, ...paged } = paginate([], 1);
    renderWithApp(<ListPager {...paged} noun={noun} onPage={vi.fn()} nothing="Cannot tell" />);
    expect(screen.getByRole('status').textContent).toBe('Cannot tell');
  });

  it('turns pages, and the focus stays on a button that goes off', async () => {
    const { user, onPage } = renderPager(34);
    expect(screen.getByRole('status').textContent).toBe('1–20 of 34');
    expect(screen.getByRole('navigation', { name: 'Pages' })).toBeTruthy();
    expect([isDisabled('Previous'), isDisabled('Next')]).toEqual([true, false]);

    await user.click(button('Next'));
    expect(onPage).toHaveBeenLastCalledWith(2);
    expect(screen.getByRole('status').textContent).toBe('21–34 of 34');
    expect([isDisabled('Previous'), isDisabled('Next')]).toEqual([false, true]);
    expect(document.activeElement).toBe(button('Next'));

    await user.keyboard('{Enter}');
    expect(onPage).toHaveBeenCalledTimes(1);
    await user.click(button('Previous'));
    expect(onPage).toHaveBeenLastCalledWith(1);
  });
});
