import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { server } from '../../../test/msw/handlers.ts';
import { useUnlink } from './mutations.ts';

it('unlinking a person makes the people and what belongs to them out of date', async () => {
  const unlinked: string[] = [];
  server.use(
    http.post('/api/users/:id/unlink', ({ params }) => {
      unlinked.push(String(params['id']));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const client = new QueryClient();
  client.setQueryData(queryKeys.users, []);
  client.setQueryData(queryKeys.userServers('u1'), []);
  const { result } = renderHook(() => useUnlink(), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  act(() => result.current.mutate('u1'));
  await waitFor(() => expect(result.current.isSuccess).toBe(true));
  expect(unlinked).toEqual(['u1']);
  expect(client.getQueryState(queryKeys.users)?.isInvalidated).toBe(true);
  expect(client.getQueryState(queryKeys.userServers('u1'))?.isInvalidated).toBe(true);
});
