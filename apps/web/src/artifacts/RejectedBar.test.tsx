import type { ArtifactView, FolderView } from '@mcp/contracts';
import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import {
  artifactAccess,
  artifactView,
  folderView,
  rejectedVersion,
  versionView,
} from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const PAGE = '/skills/deploy-docker';
const VIEW_URL = '/api/artifacts/skill/deploy-docker';
const TITLE = 'Maria rejected your version on Dec 3';
const AGAIN = 'Change it and send again';
const unpublished = { version: null, current: null, entry: null };
const rejected = rejectedVersion();

function open(view: ArtifactView, folder: FolderView = folderView(), route = PAGE) {
  server.use(
    ...artifactPageHandlers([folder]),
    http.get(VIEW_URL, () => HttpResponse.json(view)),
    http.get(`${VIEW_URL}/checks`, () => HttpResponse.json({ high: 0, warnings: 0, findings: [] })),
  );
  return renderWithApp(routes, { route });
}

/** What stands under the title of the bar. */
const under = async (title: string) => (await screen.findByText(title)).nextSibling?.textContent;

describe('a rejected version on the page of the skill', () => {
  it('is told of with the note, and leads to an edit that goes on from it', async () => {
    signIn();
    open(artifactView({ rejected }));
    expect(await under(TITLE)).toBe(
      '“Say which browsers we test.” What is published did not change.',
    );
    const link = await screen.findByRole('link', { name: AGAIN });
    expect(link.getAttribute('href')).toBe(`${PAGE}/edit?from=rejected`);
  });

  it('is not told of when the server gives none', async () => {
    signIn();
    open(artifactView());
    await screen.findByRole('link', { name: 'Edit' });
    expect(screen.queryByText(/rejected/)).toBeNull();
  });

  it.each([
    ['no note', null],
    ['an empty one', ' \n'],
  ])('says so when there is %s', async (_, reviewNote) => {
    signIn();
    open(artifactView({ rejected: { ...rejected, reviewNote } }));
    expect(await under(TITLE)).toBe('They left no note. What is published did not change.');
  });

  it('needs no name of the reviewer', async () => {
    signIn();
    open(artifactView({ rejected: { ...rejected, reviewerName: null } }));
    expect(await screen.findByText('Your version was rejected on Dec 3')).toBeTruthy();
  });

  it('shows hidden characters of the name and the note, and keeps the lines of the note', async () => {
    signIn();
    open(
      artifactView({
        rejected: { ...rejected, reviewerName: 'Ma\u202Eria', reviewNote: 'One.\nTwo\u200B.' },
      }),
    );
    expect(await under('MaU+202Eria rejected your version on Dec 3')).toBe(
      '“One.\nTwoU+200B.” What is published did not change.',
    );
    expect(screen.getByText(/One\.\s+Two/).className).toContain('whitespace-pre-line');
  });

  it.each([
    ['one who may not publish', {}, folderView({ canPublish: false })],
    ['an archived skill', { status: 'archived' as const }, folderView()],
    ['an archived folder', {}, folderView({ status: 'archived' })],
  ])('stands without the button for %s', async (_, view, folder) => {
    signIn();
    open(artifactView({ rejected, ...view }), folder);
    expect(await screen.findByText(TITLE)).toBeTruthy();
    // The rights have come.
    await screen.findByText('Go live at once');
    expect(screen.queryByRole('link', { name: AGAIN })).toBeNull();
  });

  it('of a skill with nothing published: each thing is said once', async () => {
    signIn();
    open(artifactView({ ...unpublished, rejected: { ...rejected, baseVersion: 0 } }));
    expect(await under(TITLE)).toBe('“Say which browsers we test.” Nothing is published yet.');
    expect(await screen.findByText('Your text is kept')).toBeTruthy();
    expect(await screen.findByText('Change it and send it again.')).toBeTruthy();
    expect(screen.getAllByText(/Nothing is published yet/)).toHaveLength(1);
    expect(screen.queryByText(/No version that you can see/)).toBeNull();
  });

  it.each([
    [true, 'Change it and send it again. '],
    [false, ''],
  ])(
    'while another first version waits, says when text appears: canPublish %s',
    async (may, own) => {
      signIn();
      const pending = versionView({ number: null, state: 'pending', authorId: 'u7' });
      open(
        artifactView({ ...unpublished, hasPending: true, pending, rejected }),
        folderView({ canPublish: may }),
      );
      expect(await screen.findByText('Your text is kept')).toBeTruthy();
      expect(
        await screen.findByText(
          `${own}The text appears here after a reviewer approves the first version.`,
        ),
      ).toBeTruthy();
    },
  );

  it('does not tell somebody to send it again who cannot', async () => {
    signIn();
    open(artifactView({ ...unpublished, rejected }), folderView({ canPublish: false }));
    expect(await screen.findByText('Your text is kept')).toBeTruthy();
    await screen.findByText('Go live at once');
    expect(screen.queryByText('Change it and send it again.')).toBeNull();
  });

  it.each([
    ['nothing', unpublished],
    ['a version', {}],
  ])('says nothing of what is published once that may be out of date: %s', async (_, view) => {
    signIn();
    const { queryClient } = open(artifactView({ ...view, rejected }));
    await screen.findByText(TITLE);
    server.use(http.get(VIEW_URL, () => errorResponse(400, 'internal')));
    await queryClient.invalidateQueries({ queryKey: artifactKeys.view('skill', 'deploy-docker') });
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(await under(TITLE)).toBe('“Say which browsers we test.”');
  });

  it.each([
    ['/history', true],
    ['/access', true],
    ['?version=1', false],
  ])('on %s it stands: %s', async (at, stands) => {
    signIn('admin');
    const view = artifactView({ version: 2, current: versionView({ number: 2 }), rejected });
    server.use(
      http.get(`${VIEW_URL}/history`, () => HttpResponse.json([versionView({ number: 2 })])),
      http.get(`${VIEW_URL}/access`, () => HttpResponse.json(artifactAccess())),
      http.get(`${VIEW_URL}/versions/1`, () => HttpResponse.json(versionView())),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/service-accounts', () => HttpResponse.json([])),
    );
    open(view, folderView(), `${PAGE}${at}`);
    await screen.findByText(stands ? TITLE : 'This is version 1');
    expect(screen.queryByText(TITLE) !== null).toBe(stands);
  });

  it('goes with the next answer, and the focus stays on the page', async () => {
    signIn();
    const { queryClient } = open(artifactView({ rejected }));
    (await screen.findByRole('link', { name: AGAIN })).focus();
    server.use(http.get(VIEW_URL, () => HttpResponse.json(artifactView())));
    await queryClient.invalidateQueries({ queryKey: artifactKeys.view('skill', 'deploy-docker') });
    await waitFor(() => expect(screen.queryByText(TITLE)).toBeNull());
    expect(document.activeElement).not.toBe(document.body);
    const title = screen.getByRole('heading', { level: 1, name: 'deploy-docker' });
    expect(document.activeElement?.contains(title)).toBe(true);
  });
});
