import { QueryClientProvider, useQuery } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vite-plus/test';
import { createQueryClient } from '@/api/queryClient.ts';
import { ApiError } from '@/api/errors.ts';
import { useLoaded } from './useLoaded.ts';

/** A request that waits for the test to answer it. */
function setup() {
  const client = createQueryClient();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  let resolve!: (value: string | null) => void;
  let reject!: (error: Error) => void;
  const queryFn = () =>
    new Promise<string | null>((yes, no) => {
      resolve = yes;
      reject = no;
    });
  const open = () =>
    renderHook(() => useLoaded(useQuery({ queryKey: ['part'], queryFn, retry: false })), {
      wrapper,
    });
  return {
    open,
    answer: (value: string | null) => act(async () => resolve(value)),
    fail: () => act(async () => reject(new ApiError(500, 'internal', 'x'))),
  };
}

describe('what is known of a request', () => {
  it('nothing before the first answer, then the answer, also when it is null', async () => {
    const { open, answer } = setup();
    const { result } = open();
    expect(result.current.known).toBeUndefined();
    await answer(null);
    await waitFor(() => expect(result.current.known).toBeNull());
  });

  it('nothing after a failed attempt, though the old data is there, until one succeeds', async () => {
    const { open, answer, fail } = setup();
    const first = open();
    await answer('old');
    await waitFor(() => expect(first.result.current.known).toBe('old'));

    act(() => first.result.current.retry.onRetry());
    expect(first.result.current.known).toBe('old');
    await fail();
    await waitFor(() => expect(first.result.current.failure).not.toBeNull());
    expect(first.result.current).toMatchObject({ data: 'old', known: undefined });
    first.unmount();

    // A page opened later shows no failure while it asks again, and still claims nothing.
    const second = open();
    expect(second.result.current).toMatchObject({ data: 'old', failure: null, known: undefined });
    await answer('new');
    await waitFor(() => expect(second.result.current.known).toBe('new'));
  });
});
