import { focusManager, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it } from 'vite-plus/test';
import { ApiError } from '@/api/errors.ts';
import { createQueryClient } from '@/api/queryClient.ts';
import { LOG_PAGE, useLogPages } from './useLogPages.ts';

interface Row {
  id: number;
}

afterEach(() => {
  focusManager.setFocused(undefined);
});

/** A log with the rows `total` to 1, newest first. `hold` keeps the next answers back. */
function setup(total: number) {
  const server = { total, fail: null as Error | null, late: [] as number[] };
  const asked: [cursor: number | undefined, limit: number][] = [];
  let gate: Promise<void> = Promise.resolve();
  const client = createQueryClient();
  // The retries of a server error would only take time here.
  client.setDefaultOptions({ queries: { retry: false } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const fetchPage = async (cursor: Row | undefined, limit: number): Promise<Row[]> => {
    asked.push([cursor?.id, limit]);
    await gate;
    if (server.fail) throw server.fail;
    const first = cursor ? cursor.id - 1 : server.total;
    return Array.from({ length: first }, (_, i) => first - i)
      .concat(server.late.filter((id) => id < first))
      .toSorted((a, b) => b - a)
      .slice(0, limit)
      .map((id) => ({ id }));
  };
  const { result, rerender } = renderHook(
    ({ filter }) => useLogPages({ queryKey: ['log', filter], fetchPage }),
    { wrapper, initialProps: { filter: 'a' } },
  );
  return {
    server,
    asked,
    result,
    filter: (filter: string) => rerender({ filter }),
    older: () => act(() => result.current.older()),
    newer: () => act(() => result.current.newer()),
    /** The page is `page`, with the rows from `first` to `last`. */
    shows: (page: number, first: number, last: number) =>
      waitFor(() => {
        const { rows = [], moving } = result.current;
        expect([result.current.page, rows[0]?.id, rows.at(-1)?.id, moving]).toEqual([
          page,
          first,
          last,
          false,
        ]);
      }),
    hold: () => {
      let open!: () => void;
      gate = new Promise((resolve) => {
        open = resolve;
      });
      return () => act(async () => open());
    },
    comeBack: () =>
      act(async () => {
        focusManager.setFocused(false);
        focusManager.setFocused(true);
      }),
  };
}

describe('useLogPages', () => {
  it('50 records are one page', async () => {
    const { result, asked, shows } = setup(50);
    expect(result.current).toMatchObject({ page: 1, rows: undefined, hasOlder: false });
    expect(result.current.loaded.loading).toBe(true);
    await shows(1, 50, 1);
    expect(result.current.hasOlder).toBe(false);
    expect(asked).toEqual([[undefined, LOG_PAGE + 1]]);
  });

  it('of 51 it shows 50, and the older ones begin after the 50th', async () => {
    const { result, asked, shows, older, newer } = setup(51);
    await shows(1, 51, 2);
    expect(result.current.rows).toHaveLength(50);
    expect(result.current.loaded.data).toHaveLength(50);
    expect(result.current.hasOlder).toBe(true);
    older();
    await shows(2, 1, 1);
    expect(asked.at(-1)).toEqual([2, LOG_PAGE + 1]);
    expect(result.current.hasOlder).toBe(false);
    older();
    newer();
    await shows(1, 51, 2);
    newer();
    await shows(1, 51, 2);
  });

  it('goes on from the first page as it is on the screen, so nothing is skipped', async () => {
    const { server, shows, older, comeBack } = setup(120);
    await shows(1, 120, 71);
    server.total = 123;
    await comeBack();
    await shows(1, 123, 74);
    older();
    await shows(2, 73, 24);
  });

  it('keeps the rows and the page until the next page is there', async () => {
    const { result, asked, server, hold, shows, older, comeBack } = setup(120);
    await shows(1, 120, 71);
    const open = hold();
    older();
    expect(result.current).toMatchObject({ page: 1, moving: true, hasOlder: true });
    expect(result.current.rows?.[0]?.id).toBe(120);
    expect(result.current.loaded).toMatchObject({ loading: false, failure: null });
    // A second click while it moves asks for nothing more, and the first page stands still.
    const before = asked.length;
    older();
    server.total = 123;
    await comeBack();
    expect(asked).toHaveLength(before);
    await open();
    await shows(2, 70, 21);
  });

  it('a later page does not change by itself; the first one does', async () => {
    const { server, asked, shows, older, newer, comeBack } = setup(120);
    await shows(1, 120, 71);
    await comeBack();
    await waitFor(() => expect(asked).toHaveLength(2));
    older();
    await shows(2, 70, 21);
    older();
    await shows(3, 20, 1);
    const before = asked.length;
    server.total = 125;
    await comeBack();
    expect(asked).toHaveLength(before);
    newer();
    await shows(2, 70, 21);
    newer();
    await shows(1, 125, 76);
  });

  it('asks for a later page again when one comes back to it', async () => {
    const { result, server, shows, older, newer } = setup(120);
    await shows(1, 120, 71);
    older();
    await shows(2, 70, 21);
    newer();
    await shows(1, 120, 71);
    // A slow call: its record comes when it ends, in the place of its start.
    server.late = [60.5];
    older();
    await waitFor(() => expect(result.current.rows?.map(({ id }) => id)).toContain(60.5));
    expect(result.current.page).toBe(2);
  });

  it('a failure on the way keeps the rows and the way back', async () => {
    const { result, server, asked, shows, older, newer, comeBack } = setup(160);
    await shows(1, 160, 111);
    older();
    await shows(2, 110, 61);
    server.fail = new ApiError(500, 'internal', 'x');
    older();
    await waitFor(() => expect(result.current.loaded.failure).not.toBeNull());
    await shows(2, 110, 61);
    expect(result.current.hasOlder).toBe(true);

    // It does not turn the page later by itself.
    const before = asked.length;
    server.fail = null;
    await comeBack();
    expect(asked).toHaveLength(before);

    newer();
    await shows(1, 160, 111);
    expect(result.current.loaded.failure).toBeNull();
    older();
    await shows(2, 110, 61);
    older();
    await shows(3, 60, 11);
  });

  it('a failure on the way back is tried again by Newer, and Older goes on from the rows', async () => {
    const { result, server, asked, shows, older, newer } = setup(220);
    await shows(1, 220, 171);
    older();
    await shows(2, 170, 121);
    older();
    await shows(3, 120, 71);
    const failsBack = async () => {
      server.fail = new ApiError(500, 'internal', 'x');
      newer();
      await waitFor(() => expect(result.current.stuck).toBe(true));
      server.fail = null;
      await shows(3, 120, 71);
    };
    await failsBack();
    newer();
    await shows(2, 170, 121);
    expect(result.current.stuck).toBe(false);

    older();
    await shows(3, 120, 71);
    await failsBack();
    older();
    await shows(4, 70, 21);
    expect(asked.at(-1)?.[0]).toBe(71);
  });

  it.each(['Try again', 'Older'])('after a failure %s asks for the same page', async (way) => {
    const { result, server, hold, asked, shows, older } = setup(120);
    await shows(1, 120, 71);
    server.fail = new ApiError(500, 'internal', 'x');
    older();
    await waitFor(() => expect(result.current.loaded.failure).not.toBeNull());
    server.fail = null;
    const open = hold();
    if (way === 'Older') older();
    else act(() => result.current.loaded.retry.onRetry());
    await waitFor(() => expect(result.current.moving).toBe(true));
    // The message stays until the answer, with the focus on its button.
    expect(result.current.loaded.failure).not.toBeNull();
    expect(asked.slice(-2).map(([cursor]) => cursor)).toEqual([71, 71]);
    await open();
    await shows(2, 70, 21);
    expect(result.current.loaded.failure).toBeNull();
  });

  it.each([403, 404])('takes the rows away when the server answers %i', async (status) => {
    const { result, server, shows, older } = setup(120);
    await shows(1, 120, 71);
    server.fail = new ApiError(status, 'x', 'x');
    older();
    await waitFor(() => expect(result.current.loaded.failure).not.toBeNull());
    expect(result.current).toMatchObject({ rows: undefined, hasOlder: false });
    expect(result.current.loaded.data).toBeUndefined();
  });

  it('other filters begin at the first page, without the rows of the ones before', async () => {
    const { result, server, asked, hold, shows, older, filter } = setup(120);
    await shows(1, 120, 71);
    older();
    await shows(2, 70, 21);
    const open = hold();
    server.total = 30;
    filter('b');
    expect(result.current).toMatchObject({ page: 1, rows: undefined, moving: false });
    expect(result.current.loaded.loading).toBe(true);
    await open();
    await shows(1, 30, 1);
    expect(asked.at(-1)?.[0]).toBeUndefined();
    // Back to the filters before: again from the first page.
    server.total = 120;
    filter('a');
    await shows(1, 120, 71);
  });

  it('a failure under other filters is not told of the new ones', async () => {
    const { result, server, hold, shows, filter } = setup(120);
    server.fail = new ApiError(500, 'internal', 'x');
    await waitFor(() => expect(result.current.loaded.failure).not.toBeNull());
    expect(result.current.rows).toBeUndefined();
    server.fail = null;
    const open = hold();
    filter('b');
    expect(result.current.loaded).toMatchObject({ failure: null, loading: true });
    await open();
    await shows(1, 120, 71);
  });
});
