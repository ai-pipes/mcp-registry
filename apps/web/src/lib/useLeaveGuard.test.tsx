import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { useRef } from 'react';
import { Link } from 'react-router';
import { describe, expect, it, vi } from 'vite-plus/test';
import { renderWithApp } from '../../test/setup.ts';
import { useLeaveGuard } from './useLeaveGuard.tsx';

function EditPage({
  dirty,
  done = false,
  onLeave,
}: {
  dirty: boolean;
  done?: boolean;
  onLeave?: () => void;
}) {
  const doneRef = useRef(done);
  const dialog = useLeaveGuard({ dirty, doneRef, ...(onLeave ? { onLeave } : {}) });
  return (
    <>
      <h1>Editing</h1>
      <Link to="/other">Other</Link>
      <Link to="/edit?tab=raw">Same page</Link>
      {dialog}
    </>
  );
}

function open(page: React.ReactElement) {
  return renderWithApp(
    [
      { path: '/edit', element: page },
      { path: '/other', element: <h1>Other page</h1> },
    ],
    { route: '/edit' },
  );
}

describe('useLeaveGuard', () => {
  it('asks before leaving a dirty page and lets a done page go', async () => {
    const onLeave = vi.fn();
    const { user, router, unmount } = open(<EditPage dirty onLeave={onLeave} />);
    await user.click(screen.getByRole('link', { name: 'Other' }));
    let dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Leave without saving?')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(router.state.location.pathname).toBe('/edit');
    expect(onLeave).not.toHaveBeenCalled();

    await user.click(screen.getByRole('link', { name: 'Other' }));
    dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Leave' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/other'));
    expect(onLeave).toHaveBeenCalledOnce();
    unmount();

    const done = open(<EditPage dirty done />);
    await done.user.click(screen.getByRole('link', { name: 'Other' }));
    await waitFor(() => expect(done.router.state.location.pathname).toBe('/other'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('a clean page and a change of search only leave without asking', async () => {
    const dirty = open(<EditPage dirty />);
    await dirty.user.click(screen.getByRole('link', { name: 'Same page' }));
    await waitFor(() => expect(dirty.router.state.location.search).toBe('?tab=raw'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    dirty.unmount();

    const clean = open(<EditPage dirty={false} />);
    await clean.user.click(screen.getByRole('link', { name: 'Other' }));
    await waitFor(() => expect(clean.router.state.location.pathname).toBe('/other'));
  });

  it('asks the browser before unloading only while dirty', () => {
    const { rerender } = open(<EditPage dirty />);
    const event = new Event('beforeunload', { cancelable: true });
    fireEvent(window, event);
    expect(event.defaultPrevented).toBe(true);
    rerender(<></>);
  });

  it('does not prompt on unload for a clean page', () => {
    open(<EditPage dirty={false} />);
    const event = new Event('beforeunload', { cancelable: true });
    fireEvent(window, event);
    expect(event.defaultPrevented).toBe(false);
  });
});
