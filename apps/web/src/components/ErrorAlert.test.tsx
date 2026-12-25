import { screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { renderWithApp } from '../../test/setup.ts';
import { ErrorAlert } from './ErrorAlert.tsx';

const retryButton = () =>
  within(screen.getByRole('alert')).queryByRole('button', { name: 'Try again' });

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
});
