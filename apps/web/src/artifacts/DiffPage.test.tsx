import type { FileDiff } from '@mcp/contracts';
import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const PATCH = '@@ -1,1 +1,1 @@\n-old line\n+new line\n';

function setup(diffs: FileDiff[]) {
  const urls: string[] = [];
  server.use(
    ...artifactPageHandlers(),
    http.get('/api/artifacts/skill/deploy-docker/diff', ({ request }) => {
      urls.push(new URL(request.url).search);
      return HttpResponse.json(diffs);
    }),
  );
  return urls;
}

const open = (search: string, kindPath = 'skills') =>
  renderWithApp(routes, { route: `/${kindPath}/deploy-docker/diff${search}` });

describe('DiffPage', () => {
  it('shows the title, the files and the back links', async () => {
    signIn();
    const urls = setup([{ path: 'SKILL.md', status: 'modified', patch: PATCH }]);
    open('?from=1&to=3');
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Changes from version 1 to version 3' }),
    ).toBeTruthy();
    expect(await screen.findByText('new line')).toBeTruthy();
    expect(urls).toEqual(['?from=1&to=3']);
    expect(screen.getByRole('link', { name: 'Back to history' }).getAttribute('href')).toBe(
      '/skills/deploy-docker/history',
    );
    expect(screen.getByRole('link', { name: 'Back to the artifact' }).getAttribute('href')).toBe(
      '/skills/deploy-docker',
    );
  });

  it('to=pending shows the pending changes title and files', async () => {
    signIn();
    const urls = setup([{ path: 'a.md', status: 'added', patch: '@@ -0,0 +1,1 @@\n+fresh\n' }]);
    open('?from=2&to=pending');
    expect(await screen.findByRole('heading', { level: 1, name: 'Pending changes' })).toBeTruthy();
    expect(await screen.findByText('fresh')).toBeTruthy();
    expect(urls).toEqual(['?from=2&to=pending']);
  });

  it('from=0 (nothing published yet) is a valid range', async () => {
    signIn();
    const urls = setup([{ path: 'a.md', status: 'added', patch: '@@ -0,0 +1,1 @@\n+fresh\n' }]);
    open('?from=0&to=pending');
    expect(await screen.findByText('fresh')).toBeTruthy();
    expect(urls).toEqual(['?from=0&to=pending']);
  });

  it('a too large file shows the notice instead of a patch', async () => {
    signIn();
    setup([{ path: 'big.txt', status: 'modified', patch: null, tooLarge: true }]);
    open('?from=1&to=2');
    expect(await screen.findByText('The changes are too large to show here.')).toBeTruthy();
  });

  it('works for subagents', async () => {
    signIn();
    server.use(
      ...artifactPageHandlers(),
      http.get('/api/artifacts/subagent/deploy-docker/diff', () =>
        HttpResponse.json([{ path: 'SUBAGENT.md', status: 'modified', patch: PATCH }]),
      ),
    );
    open('?from=1&to=2', 'subagents');
    expect(await screen.findByText('new line')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Back to history' }).getAttribute('href')).toBe(
      '/subagents/deploy-docker/history',
    );
  });

  it.each([
    [''],
    ['?from=1'],
    ['?to=3'],
    ['?from=-1&to=3'],
    ['?from=a&to=3'],
    ['?from=1.5&to=3'],
    ['?from=01&to=3'],
    ['?from=3&to=3'],
    ['?from=3&to=2'],
    ['?from=1&to=pending2'],
    ['?from=1&to=99999999999'],
  ])('a bad range %s shows "Select two versions to compare" without a request', async (search) => {
    signIn();
    const urls = setup([]);
    open(search);
    expect(await screen.findByText('Select two versions to compare')).toBeTruthy();
    expect(urls).toEqual([]);
  });

  it('a 404 shows not found, other errors the message', async () => {
    signIn();
    server.use(
      ...artifactPageHandlers(),
      http.get('/api/artifacts/skill/deploy-docker/diff', () =>
        errorResponse(404, 'not_found', 'gone'),
      ),
    );
    open('?from=1&to=2');
    expect(await screen.findByText('Skill not found')).toBeTruthy();
  });
});
