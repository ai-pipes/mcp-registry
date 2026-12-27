import type { FolderView, ReviewItem } from '@mcp/contracts';
import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import { folderView, reviewItem } from '../../test/fixtures.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { useWaitingReviews } from './useWaitingReviews.ts';

function Known() {
  const { known, loading } = useWaitingReviews();
  return <output>{loading ? 'loading' : (known?.length ?? 'not known')}</output>;
}

const reviewsFolder = [folderView({ canReview: true })];
const broken = () => errorResponse(500, 'internal');

describe('the reviews known to wait', () => {
  it.each<[string, 'member' | 'admin', FolderView[] | null, ReviewItem[] | null, string]>([
    ['a reviewer has those of the queue', 'member', reviewsFolder, [reviewItem()], '1'],
    ['a member who reviews nothing has none', 'member', [folderView()], null, '0'],
    ['not known without the folders of a member', 'member', null, [reviewItem()], 'not known'],
    ['not known without the queue of a reviewer', 'member', reviewsFolder, null, 'not known'],
    ['an administrator needs no folders', 'admin', null, [reviewItem()], '1'],
    ['not known without the queue of an administrator', 'admin', null, null, 'not known'],
  ])('%s', async (_name, role, folders, reviews, shown) => {
    signIn(role);
    server.use(
      http.get('/api/folders', () => (folders ? HttpResponse.json(folders) : broken())),
      http.get('/api/reviews', () => (reviews ? HttpResponse.json(reviews) : broken())),
    );
    renderWithApp([
      {
        element: (
          <AuthProvider>
            <RequireAuth />
          </AuthProvider>
        ),
        children: [{ path: '*', element: <Known /> }],
      },
    ]);
    const output = await screen.findByRole('status');
    await waitFor(() => expect(output.textContent).toBe(shown));
  });
});
