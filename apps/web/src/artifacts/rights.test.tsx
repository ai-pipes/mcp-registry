import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vite-plus/test';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { folderView } from '../../test/fixtures.ts';
import { foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { useFolderRights, usePublishableFolders } from './rights.ts';

function Probe({ slug }: { slug: string }) {
  const r = useFolderRights(slug);
  const publishable = usePublishableFolders();
  return (
    <p>
      {JSON.stringify({
        found: r.folder !== undefined,
        canPublish: r.canPublish,
        folderActive: r.folderActive,
        canReview: r.canReview,
        isAdmin: r.isAdmin,
        publishable: publishable.map((f) => f.slug),
      })}
    </p>
  );
}

const renderProbe = (slug: string) =>
  renderWithApp(
    [
      {
        element: (
          <AuthProvider>
            <Probe slug={slug} />
          </AuthProvider>
        ),
        path: '/',
      },
    ],
    {
      route: '/',
    },
  );

describe('folder rights', () => {
  it('keeps the publish right of an archived folder and reports it as not active', async () => {
    signIn('admin');
    server.use(
      foldersHandler([
        folderView({ slug: 'b', name: 'B' }),
        folderView({ slug: 'a', name: 'A', canReview: true }),
        folderView({ slug: 'old', name: 'Old', status: 'archived' }),
        folderView({ slug: 'ro', name: 'Ro', canPublish: false }),
      ]),
    );
    renderProbe('old');
    const text = (await screen.findByText(/"found":true/)).textContent ?? '';
    expect(JSON.parse(text)).toEqual({
      found: true,
      canPublish: true,
      folderActive: false,
      canReview: false,
      isAdmin: true,
      publishable: ['a', 'b'],
    });
  });

  it('keeps the review right of an archived folder', async () => {
    signIn();
    server.use(
      foldersHandler([
        folderView({ slug: 'old', name: 'Old', status: 'archived', canReview: true }),
      ]),
    );
    renderProbe('old');
    const text = (await screen.findByText(/"found":true/)).textContent ?? '';
    expect(JSON.parse(text)).toMatchObject({ canReview: true, folderActive: false });
  });

  it('an unknown folder grants nothing', async () => {
    signIn();
    server.use(foldersHandler());
    renderProbe('nope');
    const text = (await screen.findByText(/"publishable":\["general"\]/)).textContent ?? '';
    expect(JSON.parse(text)).toMatchObject({
      found: false,
      canPublish: false,
      folderActive: false,
      isAdmin: false,
    });
  });
});
