// What an edit begins with, what the page says of it, and how the person changes it.
import type { ArtifactView, FileDiff, FolderView, VersionView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { strings } from '@/strings.ts';
import { findEditor, typeInEditor } from '../../test/codemirror.ts';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { readMultipart } from '../../test/multipart.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { draftKey, saveDraft, textFile, unfreezeDrafts, type Draft } from './draft.ts';

const SLUG = 'deploy-docker';
const VIEW_URL = `/api/artifacts/skill/${SLUG}`;
const EDIT = `/skills/${SLUG}/edit`;
const WAITING = `${EDIT}?from=waiting`;
const KEY = draftKey('skill', SLUG);

const file = (path: string, sha: string, binary = false) => ({
  path,
  size: 9,
  binary,
  sha256: sha.repeat(64),
});
const waiting = (n: number, over: Partial<VersionView> = {}) =>
  versionView({
    id: `00000000-0000-4000-8000-00000000050${n}`,
    number: null,
    state: 'pending',
    baseVersion: 1,
    publishedAt: null,
    files: [file('SKILL.md', String(n)), file('scripts/run.sh', 'a')],
    ...over,
  });
const withWaiting = (over: Partial<VersionView> = {}, view: Partial<ArtifactView> = {}) =>
  artifactView({ hasPending: true, pending: waiting(1, over), ...view });
const reviewed = folderView({ review: 'required' });

/** The diff from nothing: `SKILL.md` with one line, and the other file. */
const diffOf = (line: string): FileDiff[] => [
  {
    path: 'SKILL.md',
    status: 'added',
    patch: `--- SKILL.md\n+++ SKILL.md\n@@ -0,0 +1,1 @@\n+${line}\n`,
  },
  { path: 'scripts/run.sh', status: 'added', patch: null },
];

/** Opens the page; what is sent is recorded. `view` is read at each request. */
function open(
  route: string,
  view: ArtifactView | (() => ArtifactView),
  {
    folder = reviewed,
    line = () => '# Waiting',
  }: { folder?: FolderView; line?: () => string } = {},
) {
  const now = typeof view === 'function' ? view : () => view;
  const sent: Awaited<ReturnType<typeof readMultipart>>[] = [];
  server.use(
    ...artifactPageHandlers([folder]),
    http.get(VIEW_URL, () => HttpResponse.json(now())),
    http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diffOf(line()))),
    http.put(VIEW_URL, async ({ request }) => {
      sent.push(await readMultipart(request));
      return HttpResponse.json({ kind: 'skill', slug: SLUG, version: waiting(9) });
    }),
  );
  return { ...renderWithApp(routes, { route }), sent };
}

const text = async () => (await findEditor()).state.doc.toString();
const button = (name: string) => screen.getByRole('button', { name });
const draft = (over: Partial<Draft> = {}): Draft => ({
  user: 'u1',
  slug: SLUG,
  baseVersion: 1,
  message: '',
  files: [textFile('SKILL.md', '# Mine\n')],
  reupload: [],
  ...over,
});

beforeEach(() => {
  sessionStorage.clear();
  unfreezeDrafts();
});

describe('a version that waits', () => {
  it('is told of with whose it is, and what sending does to it', async () => {
    signIn();
    open(EDIT, withWaiting({ authorId: 'u7', authorName: 'Dmitry' }));
    expect(await text()).toBe('# Deploy\n');
    expect(screen.getByText('Dmitry’s version from Dec 1 waits for review')).toBeTruthy();
    expect(
      screen.getByText(
        'You are changing version 1, the published one. What you send replaces the waiting version.',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(strings.editor.waits.maybe)).toBeNull();
  });

  it.each([
    ['one’s own', {}, 'Your version from Dec 1 waits for review'],
    [
      'that of nobody known',
      { authorId: 'u7', authorName: null },
      'A version from Dec 1 waits for review',
    ],
  ])('is named when it is %s', async (_, over, title) => {
    signIn();
    open(EDIT, withWaiting(over));
    expect(await screen.findByText(title)).toBeTruthy();
  });

  it('is not said to be replaced where changes are published at once', async () => {
    signIn();
    open(EDIT, withWaiting(), { folder: folderView() });
    await findEditor();
    expect(screen.getByText(/the waiting version can only be rejected\.$/)).toBeTruthy();
    expect(screen.queryByText(/replaces the waiting version/)).toBeNull();
  });

  it('that the person is not told of is only said to be possible', async () => {
    signIn();
    open(EDIT, artifactView());
    expect(await screen.findByText(strings.editor.waits.maybe)).toBeTruthy();
  });

  it.each([
    ['a reviewer, who would see it', folderView({ review: 'required', canReview: true })],
    ['a folder without a review', folderView()],
  ])('is not brought up for %s', async (_, folder) => {
    signIn();
    open(EDIT, artifactView(), { folder });
    await findEditor();
    expect(screen.queryByText(strings.editor.waits.maybe)).toBeNull();
  });
});

describe('going on from the waiting version', () => {
  it('opens at once without changes, and sends its text over the published version', async () => {
    signIn();
    const { user, router, sent } = open(EDIT, withWaiting());
    await findEditor();
    await user.click(button('Continue from it'));
    expect(await screen.findByText('You go on from the waiting version.')).toBeTruthy();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(await text()).toBe('# Waiting\n');
    expect(router.state.location.search).toBe('?from=waiting');
    // It is that text already.
    expect(screen.queryByRole('button', { name: 'Continue from it' })).toBeNull();
    await user.click(button('Send for review'));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.fields).toEqual({ baseVersion: '1', keep: '["scripts/run.sh"]' });
    expect(sent[0]!.files).toEqual({ 'SKILL.md': '# Waiting\n' });
  });

  it('asks when there are changes; refused, they stay', async () => {
    signIn();
    const { user } = open(EDIT, withWaiting());
    typeInEditor(await findEditor(), 'mine\n');
    await user.click(button('Continue from it'));
    const dialog = await screen.findByRole('alertdialog', { name: 'Drop your changes?' });
    expect(
      within(dialog).getByText('You start again from the version that waits for review.'),
    ).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(await text()).toBe('# Deploy\nmine\n');

    await user.click(button('Continue from it'));
    await user.click(await screen.findByRole('button', { name: 'Drop them' }));
    expect(await screen.findByText('You go on from the waiting version.')).toBeTruthy();
    expect(await text()).toBe('# Waiting\n');
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('back to the published one', async () => {
    signIn();
    const { user, router } = open(WAITING, withWaiting());
    expect(await text()).toBe('# Waiting\n');
    await user.click(button('Start from version 1 instead'));
    await screen.findByRole('button', { name: 'Continue from it' });
    expect(await text()).toBe('# Deploy\n');
    expect(router.state.location.search).toBe('');
  });

  it('takes the version that replaced it while it was read', async () => {
    signIn();
    let n = 1;
    open(WAITING, () => artifactView({ hasPending: true, pending: waiting(n) }), {
      line: () => {
        // Sent between the artifact and the diff.
        n = 2;
        return '# Newer';
      },
    });
    expect(await text()).toBe('# Newer\n');
    expect(screen.getByText('You go on from the waiting version.')).toBeTruthy();
    expect(screen.getByText(/^You are changing its text\./)).toBeTruthy();
  });

  it('that could not be read says so and can be tried again', async () => {
    signIn();
    const app = open(WAITING, withWaiting());
    server.use(http.get(`${VIEW_URL}/diff`, () => errorResponse(500, 'internal')));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain(strings.editor.waitingFailed);
    server.use(http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diffOf('# Waiting'))));
    await app.user.click(within(alert).getByRole('button'));
    expect(await text()).toBe('# Waiting\n');
  });

  it('is passed over when nothing waits, and so is a rejected version', async () => {
    signIn();
    const first = open(WAITING, artifactView());
    expect(await text()).toBe('# Deploy\n');
    first.unmount();
    open(`${EDIT}?from=rejected`, withWaiting());
    expect(await text()).toBe('# Deploy\n');
  });

  it('made from an older version says what it replaces, with the comparison', async () => {
    signIn();
    open(
      WAITING,
      withWaiting({ baseVersion: 1 }, { version: 2, current: versionView({ number: 2 }) }),
    );
    await findEditor();
    expect(
      screen.getByText(/It was made from version 1, and version 2 is published now\./),
    ).toBeTruthy();
    const link = screen.getByRole('link', { name: 'Compare versions 1 and 2' });
    expect(link.getAttribute('href')).toMatch(/from=1&to=2$/);
    expect(link.getAttribute('target')).toBe('_blank');
  });

  it('lists the binary files that differ, to be uploaded again', async () => {
    signIn();
    open(
      WAITING,
      withWaiting({
        files: [file('SKILL.md', '1'), file('scripts/run.sh', 'b', true)],
      }),
    );
    await findEditor();
    expect(screen.getByText('Upload these files again')).toBeTruthy();
    expect(screen.getByText(/^scripts\/run\.sh/).textContent).toContain(
      strings.editor.reuploadMissing,
    );
    expect(screen.getByText('1 file')).toBeTruthy();
  });
});

describe('a draft', () => {
  it('wins over the address, and "Drop them" starts from what the address names', async () => {
    saveDraft(KEY, draft());
    signIn();
    const { user } = open(WAITING, withWaiting());
    expect(await text()).toBe('# Mine\n');
    await user.click(button('Drop them'));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText(strings.editor.drop.again.waiting)).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    await waitFor(() => expect(screen.queryByText(strings.editor.draftRestored)).toBeNull());
    expect(await text()).toBe('# Waiting\n');
    expect(sessionStorage.getItem(KEY)).toBeNull();
    // The button went with its bar.
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
  });

  it('remembers that it began with a version that another one has replaced', async () => {
    saveDraft(KEY, draft({ from: { kind: 'waiting', versionId: 'gone', baseVersion: 1 } }));
    signIn();
    open(EDIT, withWaiting());
    await findEditor();
    expect(screen.getByText(strings.editor.from.earlier)).toBeTruthy();
    expect(screen.getByText(/^You are changing another text\./)).toBeTruthy();
    expect(button('Continue from it')).toBeTruthy();
  });
});

describe('a concurrent edit', () => {
  it('"Drop my text" asks, and opens the version that was published', async () => {
    signIn();
    let version = 1;
    const { user } = open(EDIT, () =>
      version === 1
        ? artifactView()
        : artifactView({
            version: 2,
            current: versionView({ number: 2 }),
            entry: { path: 'SKILL.md', content: '# Theirs\n', sha256: 'c'.repeat(64) },
          }),
    );
    server.use(
      http.put(VIEW_URL, () => {
        version = 2;
        return errorResponse(409, 'version_conflict', 'conflict');
      }),
    );
    typeInEditor(await findEditor(), 'mine\n');
    await user.click(button('Send for review'));
    const bar = await screen.findByRole('alert');
    expect(within(bar).getByText(strings.editor.conflict(2))).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Send over version 2' })).toBeTruthy();
    await user.click(within(bar).getByRole('button', { name: 'Drop my text' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText(strings.editor.drop.again.published)).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    await waitFor(() => expect(screen.queryByText(strings.editor.conflict(2))).toBeNull());
    expect(await text()).toBe('# Theirs\n');
  });
});
