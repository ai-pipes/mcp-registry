import { render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { renderWithApp } from '../../test/setup.ts';
import { ErrorAlert } from './ErrorAlert.tsx';

const retryButton = () =>
  within(screen.getByRole('alert')).queryByRole('button', { name: 'Try again' });

const failed = (failures: number, retrying: boolean) => (
  <ErrorAlert title="Old" message="No" onRetry={() => {}} failures={failures} retrying={retrying} />
);
const text = () => [screen.getByText('Old'), screen.getByText('No')];

describe('ErrorAlert', () => {
  it('has no button without onRetry', () => {
    renderWithApp(<ErrorAlert message="The list did not load." />);
    expect(screen.getByRole('alert').textContent).toContain('The list did not load.');
    expect(retryButton()).toBeNull();
  });

  it('tries again', async () => {
    const onRetry = vi.fn();
    const { user } = renderWithApp(<ErrorAlert message="No" onRetry={onRetry} />);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('waits for the running attempt, and the button keeps the focus', async () => {
    const onRetry = vi.fn();
    const { user } = renderWithApp(<ErrorAlert message="No" onRetry={onRetry} retrying />);
    await user.tab();
    expect(document.activeElement).toBe(retryButton());
    expect(retryButton()?.getAttribute('aria-disabled')).toBe('true');
    await user.keyboard('{Enter}');
    expect(onRetry).not.toHaveBeenCalled();
  });

  it('puts the same text in again only after one more failure', () => {
    const { rerender } = render(failed(1, false));
    const button = retryButton();
    const first = text();
    rerender(failed(1, true));
    expect(text().map((node, i) => node === first[i])).toEqual([true, true]);
    rerender(failed(2, false));
    expect(text().map((node, i) => node === first[i])).toEqual([false, false]);
    expect(retryButton()).toBe(button);
  });
});

it('"Try again" is described by the title of its own alert', () => {
  renderWithApp(
    <>
      <ErrorAlert title="No tokens" onRetry={() => {}} />
      <ErrorAlert title="No reviews" onRetry={() => {}} />
    </>,
  );
  const buttons = screen.getAllByRole('button', { name: 'Try again' });
  expect(
    buttons.map((b) => document.getElementById(b.getAttribute('aria-describedby') ?? '')),
  ).toEqual([screen.getByText('No tokens'), screen.getByText('No reviews')]);
});
