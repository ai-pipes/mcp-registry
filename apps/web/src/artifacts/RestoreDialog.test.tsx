import type { ArtifactView, FolderView } from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const current = { version: 2, current: versionView({ number: 2 }) };
const pending = versionView({
  number: null,
  state: 'pending',
  authorId: 'u7',
  authorName: 'Dmitry',
});
const reviewed = folderView({ review: 'required' });

/** The question about version 1, on the page of that version. */
async function question(view: ArtifactView, folder: FolderView) {
  const path = `/api/artifacts/${view.kind}/deploy-docker`;
  server.use(
    ...artifactPageHandlers([folder]),
    http.get(path, () => HttpResponse.json(view)),
    http.get(`${path}/versions/1`, () => HttpResponse.json(versionView())),
    http.get(`${path}/file`, () => new HttpResponse('text')),
  );
  const { user } = renderWithApp(routes, { route: `/${view.kind}s/deploy-docker?version=1` });
  await user.click(await screen.findByRole('button', { name: 'Restore it' }));
  const dialog = await screen.findByRole('alertdialog', { name: 'Restore version 1?' });
  return within(dialog).getByText(/^Its content becomes/).textContent;
}

const NEW = 'Its content becomes a new version.';
const STAY = 'Older versions stay as they are.';
const WAITS = 'Changes in General are reviewed, so it waits for a reviewer first.';
const MAYBE = 'If another version waits for review, this one replaces it.';

describe('RestoreDialog', () => {
  it('says that agents get it at once', async () => {
    signIn();
    expect(await question(artifactView(current), folderView())).toBe(
      `${NEW} Agents get it at once. ${STAY}`,
    );
  });

  it('a subagent is published at once', async () => {
    signIn();
    const view = artifactView({ ...current, kind: 'subagent' });
    expect(await question(view, folderView())).toBe(`${NEW} It is published at once. ${STAY}`);
  });

  it('without a review a waiting version stays, and nothing is said of it', async () => {
    signIn();
    const view = artifactView({ ...current, pending, hasPending: true });
    expect(await question(view, folderView())).toBe(`${NEW} Agents get it at once. ${STAY}`);
  });

  it.each([
    [
      'another person',
      'u1',
      'The version that Dmitry sent for review is replaced by it and is lost.',
    ],
    [
      'the same person',
      'u7',
      'The version that you sent for review is replaced by it and is lost.',
    ],
  ])('names the waiting version that it replaces, by %s', async (_, me, says) => {
    signIn('member', me);
    const view = artifactView({ ...current, pending, hasPending: true });
    expect(await question(view, reviewed)).toBe(`${NEW} ${WAITS} ${says} ${STAY}`);
  });

  it('names no author when that one is not known', async () => {
    signIn('admin');
    const view = artifactView({
      ...current,
      pending: { ...pending, authorName: null },
      hasPending: true,
    });
    expect(await question(view, reviewed)).toBe(
      `${NEW} ${WAITS} The version that unknown user sent for review is replaced by it and is lost. ${STAY}`,
    );
  });

  it('tells who cannot see a waiting version that there may be one', async () => {
    signIn();
    expect(await question(artifactView(current), reviewed)).toBe(
      `${NEW} ${WAITS} ${MAYBE} ${STAY}`,
    );
  });

  it.each([
    ['a reviewer', 'member' as const, true],
    ['an administrator', 'admin' as const, false],
  ])('%s would see it, so nothing is said when none waits', async (_, role, canReview) => {
    signIn(role);
    expect(await question(artifactView(current), { ...reviewed, canReview })).toBe(
      `${NEW} ${WAITS} ${STAY}`,
    );
  });
});
