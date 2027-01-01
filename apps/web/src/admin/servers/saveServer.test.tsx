import { act, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { useState } from 'react';
import { expect, it } from 'vite-plus/test';
import { queryKeys, useServer } from '@/api/queries.ts';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { bodyOf } from './formModel.ts';
import { useSavePart } from './saveServer.ts';

const NAME = {
  read: ({ name }: { name: string }) => name,
  same: (a: string, b: string) => a === b,
};
const OLD = serverView({ version: 0 });

function Rename() {
  const { data } = useServer('gitea');
  const save = useSavePart('gitea');
  const value = 'New';
  const [ended, setEnded] = useState('');
  const body = () => ({ ...bodyOf(OLD), name: value });
  const rename = async () => setEnded((await save(OLD, { ...NAME, value, body })).is);
  return (
    <>
      <button type="button" onClick={() => void rename()}>
        {data?.name}
      </button>
      <p>{ended}</p>
    </>
  );
}

it('an older answer that was under way does not take the place of the saved server', async () => {
  let asked = 0;
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  server.use(
    http.get('/api/servers/gitea', async () => {
      asked += 1;
      if (asked > 1) await held;
      return HttpResponse.json(OLD);
    }),
    http.put('/api/servers/gitea', () => HttpResponse.json({ ...OLD, name: 'New', version: 1 })),
  );
  const { user, queryClient } = renderWithApp(<Rename />);
  await screen.findByRole('button', { name: 'Gitea' });
  const key = queryKeys.server('gitea');
  const refresh = queryClient.refetchQueries({ queryKey: key });
  await user.click(screen.getByRole('button'));
  await screen.findByRole('button', { name: 'New' });
  release();
  await refresh;
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(queryClient.getQueryData(key)).toMatchObject({ name: 'New', version: 1 });
});

it.each([
  ['a newer one that came first stays', 2, 'Theirs'],
  ['one without a version does not', undefined, 'New'],
])('the answer about a saved server: %s', async (_, version, shown) => {
  server.use(
    http.get('/api/servers/gitea', () => HttpResponse.json(OLD)),
    http.put('/api/servers/gitea', () => HttpResponse.json({ ...OLD, name: 'New', version: 1 })),
  );
  const { user, queryClient } = renderWithApp(<Rename />);
  await screen.findByRole('button', { name: 'Gitea' });
  act(() => {
    queryClient.setQueryData(queryKeys.server('gitea'), { ...OLD, name: 'Theirs', version });
  });
  await user.click(await screen.findByRole('button', { name: 'Theirs' }));
  await screen.findByText('saved');
  expect(screen.getByRole('button').textContent).toBe(shown);
});

/** The edit is refused, and the read of the server after it waits for `release`, then gives `answer`. */
async function rereadHeld(answer: Partial<typeof OLD>) {
  let asked = 0;
  const edits: number[] = [];
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  server.use(
    http.get('/api/servers/gitea', async () => {
      asked += 1;
      if (asked === 1) return HttpResponse.json(OLD);
      await held;
      return HttpResponse.json({ ...OLD, ...answer });
    }),
    http.put('/api/servers/gitea', () => {
      edits.push(asked);
      return errorResponse(409, 'server_conflict', 'changed');
    }),
  );
  const app = renderWithApp(<Rename />);
  await app.user.click(await screen.findByRole('button', { name: 'Gitea' }));
  await waitFor(() => expect(asked).toBe(2));
  return { ...app, release, edits };
}

it('after a refusal the answer of the server counts, although another save cancels its query', async () => {
  const { queryClient, release, edits } = await rereadHeld({ name: 'New', version: 2 });
  await queryClient.cancelQueries({ queryKey: queryKeys.server('gitea'), exact: true });
  release();
  await screen.findByText('saved');
  // Not from the earlier answer, over which it would have been sent once more.
  expect(edits).toHaveLength(1);
  expect(queryClient.getQueryData(queryKeys.server('gitea'))).toMatchObject({ version: 2 });
});

it('what is read after a refusal does not take the place of a newer answer', async () => {
  const { queryClient, release } = await rereadHeld({ name: 'Theirs', version: 2 });
  act(() => {
    queryClient.setQueryData(queryKeys.server('gitea'), { ...OLD, name: 'Latest', version: 3 });
  });
  release();
  await screen.findByText('changed');
  expect(screen.getByRole('button').textContent).toBe('Latest');
});
