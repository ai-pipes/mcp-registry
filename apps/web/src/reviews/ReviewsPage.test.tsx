import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactSummary, folderView, reviewItem, versionView } from '../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

describe('ReviewsPage', () => {
  it('lists pending versions and links to their review', async () => {
    signIn('member', 'u2');
    const item = reviewItem({
      artifact: artifactSummary({
        kind: 'subagent',
        slug: 'code-reviewer',
        name: 'Code reviewer',
        folder: { slug: 'ops', name: 'Operations' },
      }),
      pending: versionView({
        id: '00000000-0000-4000-8000-000000000009',
        number: null,
        state: 'pending',
        baseVersion: 3,
        authorName: 'Boris',
        message: 'Tighten the prompt',
        createdAt: '2026-12-05T09:30:00Z',
      }),
    });
    const fresh = reviewItem({
      artifact: artifactSummary({ slug: 'fresh skill?', name: 'Fresh', version: null }),
      pending: versionView({ number: null, state: 'pending', baseVersion: 0, authorName: 'Cleo' }),
    });
    server.use(http.get('/api/reviews', () => HttpResponse.json([item, fresh])));
    renderWithApp(routes, { route: '/reviews' });

    const row = (await screen.findByRole('link', { name: 'Code reviewer' })).closest('tr')!;
    const r = within(row);
    expect(r.getByText('subagent')).toBeTruthy();
    expect(r.getByText('code-reviewer')).toBeTruthy();
    expect(r.getByText('Operations')).toBeTruthy();
    expect(r.getByText('Boris')).toBeTruthy();
    expect(r.getByText('Tighten the prompt')).toBeTruthy();
    expect(r.getByText('Update of version 3')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Code reviewer' }).getAttribute('href')).toBe(
      '/reviews/subagent/code-reviewer',
    );

    const fresher = screen.getByRole('link', { name: 'Fresh' });
    expect(fresher.getAttribute('href')).toBe('/reviews/skill/fresh%20skill%3F');
    expect(within(fresher.closest('tr')!).getByText('New')).toBeTruthy();
  });

  it('an empty queue says nothing waits for review', async () => {
    signIn('member', 'u2');
    server.use(http.get('/api/reviews', () => HttpResponse.json([])));
    renderWithApp(routes, { route: '/reviews' });
    expect(await screen.findByText('Nothing is waiting for your review')).toBeTruthy();
  });

  it('a failed queue shows the error', async () => {
    signIn('member', 'u2');
    server.use(http.get('/api/reviews', () => errorResponse(500, 'internal')));
    renderWithApp(routes, { route: '/reviews' });
    expect(await screen.findByRole('alert')).toBeTruthy();
  });

  it('the menu offers Reviews between Library and My agents', async () => {
    signIn('member', 'u2');
    server.use(
      foldersHandler([folderView({ canReview: true })]),
      http.get('/api/reviews', () => HttpResponse.json([])),
    );
    renderWithApp(routes, { route: '/reviews' });
    await screen.findByText('Nothing is waiting for your review');
    await screen.findByRole('link', { name: 'Reviews' });
    const nav = within(screen.getAllByRole('navigation', { name: 'Navigation' })[0]!);
    const names = nav.getAllByRole('link').map((l) => l.textContent);
    expect(names.indexOf('Reviews')).toBe(names.indexOf('Library') + 1);
    expect(names.indexOf('My agents')).toBe(names.indexOf('Reviews') + 1);
  });
});
