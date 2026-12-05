import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { TokensPage } from './TokensPage.tsx';

const grant = {
  id: 'g1',
  clientName: 'Claude',
  clientUri: null,
  startedAt: '2026-12-01T10:00:00Z',
  lastUsedAt: '2026-12-04T10:00:00Z',
};

describe('Connected clients', () => {
  it('lists clients and revokes one after confirmation', async () => {
    let list = [grant];
    const deleted: string[] = [];
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([])),
      http.get('/api/oauth/grants', () => HttpResponse.json(list)),
      http.delete('/api/oauth/grants/:id', ({ params }) => {
        deleted.push(String(params.id));
        list = [];
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(<TokensPage />, { route: '/tokens' });
    expect(await screen.findByRole('heading', { name: 'Connected clients' })).toBeTruthy();
    expect(await screen.findByText('Claude')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(deleted).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }));
    await waitFor(() => expect(deleted).toEqual(['g1']));
    expect(await screen.findByText('No connected clients')).toBeTruthy();
  });
});
