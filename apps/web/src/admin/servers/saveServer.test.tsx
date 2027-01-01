import { act, screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { useState } from 'react';
import { expect, it } from 'vite-plus/test';
import { queryKeys, useServer } from '@/api/queries.ts';
import { serverView } from '../../../test/fixtures.ts';
import { server } from '../../../test/msw/handlers.ts';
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
