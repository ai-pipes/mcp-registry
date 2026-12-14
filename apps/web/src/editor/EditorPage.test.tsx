import type { ArtifactView, FileDiff, FolderView, VersionView } from '@mcp/contracts';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, delay, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { strings } from '@/strings.ts';
import { findEditor, typeInEditor } from '../../test/codemirror.ts';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { readMultipart } from '../../test/multipart.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { frontMatterName } from '@/lib/frontMatter.ts';
import { draftKey, unfreezeDrafts } from './draft.ts';

const SLUG = 'deploy-docker';
const VIEW_URL = `/api/artifacts/skill/${SLUG}`;
const EDIT = `/skills/${SLUG}/edit`;

type Sent = { fields: Record<string, string>; files: Record<string, string> };

const published = (n: number, over: Partial<VersionView> = {}) =>
  versionView({ id: `00000000-0000-4000-8000-00000000020${n}`, number: n, ...over });

const answer = (version: VersionView) => HttpResponse.json({ kind: 'skill', slug: SLUG, version });

/**
 * The edit page of `deploy-docker` (`view`, version 1 by default) and what the artifact page reads
 * after a save; every PUT is recorded and answered by `reply` (version 2 published by default).
 */
function setupEdit(
  view: ArtifactView | (() => ArtifactView) = artifactView(),
  reply: (sent: Sent, n: number) => Response = () => answer(published(2)),
  folders: FolderView[] = [folderView()],
) {
  const sent: Sent[] = [];
  server.use(
    ...artifactPageHandlers(folders),
    http.get(VIEW_URL, () => HttpResponse.json(typeof view === 'function' ? view() : view)),
    http.put(VIEW_URL, async ({ request }) => {
      const body = await readMultipart(request);
      sent.push(body);
      return reply(body, sent.length);
    }),
  );
  return sent;
}

/** The edit page's reads only (`view` per request); the test answers PUT itself. */
function common(view: () => ArtifactView) {
  server.use(
    ...artifactPageHandlers(),
    http.get(VIEW_URL, () => HttpResponse.json(view())),
  );
}

/** The diff from 0 of a pending `SKILL.md` holding one line. */
const addedSkill = (text: string): FileDiff[] => [
  {
    path: 'SKILL.md',
    status: 'added',
    patch: `--- SKILL.md\n+++ SKILL.md\n@@ -0,0 +1,1 @@\n+${text}\n`,
  },
];

const save = () => screen.getByRole('button', { name: 'Save' });

beforeEach(() => {
  sessionStorage.clear(); // unmounting a dirty editor (cleanup) flushes its draft
  unfreezeDrafts();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('EditorPage: new skill', () => {
  it('creating sends slug, folder, message and SKILL.md, then opens the skill', async () => {
    signIn();
    const sent: Sent[] = [];
    server.use(
      ...artifactPageHandlers([folderView({ slug: 'devops', name: 'DevOps' }), folderView()]),
      http.post('/api/artifacts/skill', async ({ request }) => {
        sent.push(await readMultipart(request));
        return answer(published(1));
      }),
      http.get(VIEW_URL, () => HttpResponse.json(artifactView())),
    );
    const { user, router } = renderWithApp(routes, { route: '/skills/new' });
    // `general` is the default folder when the caller may publish there.
    expect((await screen.findByRole('combobox', { name: 'Folder' })).textContent).toContain(
      'General',
    );
    await user.type(screen.getByLabelText('Slug'), SLUG);
    // The untouched template follows the slug.
    expect((await findEditor()).state.doc.toString()).toBe(strings.editor.template(SLUG));
    await user.type(screen.getByLabelText('Change message'), 'first');
    await user.click(save());

    expect(await screen.findByText('Skill created')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
    expect(sent).toHaveLength(1);
    expect(sent[0]!.fields).toEqual({ slug: SLUG, folder: 'general', message: 'first' });
    expect(sent[0]!.files).toEqual({ 'SKILL.md': strings.editor.template(SLUG) });
    expect(sessionStorage.getItem(draftKey('skill'))).toBeNull();
  });

  it('the template quotes a slug the server would read as a number', () => {
    expect(strings.editor.template('0b101')).toContain('name: "0b101"\n');
    expect(frontMatterName(strings.editor.template('1e3'))).toBe('1e3');
    expect(strings.editor.template(SLUG)).toContain(`name: ${SLUG}\n`);
  });

  it('a slug that is not kebab-case is refused under the field without a request', async () => {
    signIn();
    server.use(...artifactPageHandlers());
    const { user } = renderWithApp(routes, { route: '/skills/new' });
    await user.type(await screen.findByLabelText('Slug'), 'Bad Slug');
    await user.click(save());
    expect(await screen.findByText(strings.editor.slugInvalid)).toBeTruthy();
  });

  it('"exists" on create shows under the slug field', async () => {
    signIn();
    server.use(
      ...artifactPageHandlers(),
      http.post('/api/artifacts/skill', () =>
        errorResponse(409, 'exists', `skill "${SLUG}" already exists`),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/skills/new' });
    const slug = await screen.findByLabelText('Slug');
    await user.type(slug, SLUG);
    await user.click(save());
    const error = await screen.findByText('A skill with this slug already exists');
    expect(slug.getAttribute('aria-describedby')).toContain(error.id);
  });

  it('a "folder: …" refusal shows under the folder field', async () => {
    signIn();
    server.use(
      ...artifactPageHandlers(),
      http.post('/api/artifacts/skill', () =>
        errorResponse(400, 'invalid_request', 'folder: folder "general" is archived'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/skills/new' });
    await user.type(await screen.findByLabelText('Slug'), SLUG);
    await user.click(save());
    const error = await screen.findByText('folder: folder "general" is archived');
    expect(
      screen.getByRole('combobox', { name: 'Folder' }).getAttribute('aria-describedby'),
    ).toContain(error.id);
  });

  it('without a folder to publish into says so and shows no form', async () => {
    signIn();
    server.use(...artifactPageHandlers([folderView({ canPublish: false })]));
    renderWithApp(routes, { route: '/skills/new' });
    expect(await screen.findByText(strings.editor.noFolders)).toBeTruthy();
    expect(screen.queryByLabelText('Slug')).toBeNull();
  });
});

describe('EditorPage: editing', () => {
  it('with only SKILL.md changed it sends that part, baseVersion 1 and keeps every other path', async () => {
    signIn();
    const sent = setupEdit();
    const { user, router } = renderWithApp(routes, { route: EDIT });
    const view = await findEditor();
    // The entry file of the current version comes with the artifact: no file request.
    expect(view.state.doc.toString()).toBe('# Deploy\n');
    typeInEditor(view, 'More.\n');
    await user.click(save());

    expect(await screen.findByText('Saved: version 2')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
    expect(sent[0]!.fields).toEqual({ baseVersion: '1', keep: '["scripts/run.sh"]' });
    expect(sent[0]!.files).toEqual({ 'SKILL.md': '# Deploy\nMore.\n' });
  });

  it('counts the change message in code points, not UTF-16 units, and has no maxLength', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x');
    const message = screen.getByLabelText<HTMLTextAreaElement>('Change message');
    expect(message.maxLength).toBe(-1);
    fireEvent.change(message, { target: { value: '😀'.repeat(2000) } });
    expect(screen.getByText('0 characters left')).toBeTruthy();
    await user.click(save());
    await screen.findByText('Saved: version 2');
    expect(sent[0]!.fields.message).toBe('😀'.repeat(2000));
  });

  it('a change message over 2000 code points is refused under the field before any request', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x');
    const message = screen.getByLabelText('Change message');
    fireEvent.change(message, { target: { value: '😀'.repeat(2001) } });
    await user.click(save());
    const error = await screen.findByText('The change message is at most 2000 characters');
    expect(message.getAttribute('aria-describedby')).toContain(error.id);
    expect(sent).toEqual([]);
  });

  it('a kept file is read from the base version when opened and sent once changed', async () => {
    signIn();
    const sent = setupEdit();
    let reads = 0;
    server.use(
      http.get(`${VIEW_URL}/file`, ({ request }) => {
        reads++;
        const url = new URL(request.url);
        expect(url.searchParams.get('path')).toBe('scripts/run.sh');
        expect(url.searchParams.get('version')).toBe('1');
        return HttpResponse.text('echo hi\n');
      }),
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    await findEditor();
    await user.click(screen.getByRole('button', { name: /^scripts\/run\.sh/ }));
    await waitFor(async () => expect((await findEditor()).state.doc.toString()).toBe('echo hi\n'));
    typeInEditor(await findEditor(), 'echo bye\n');
    await user.click(save());
    await screen.findByText('Saved: version 2');
    expect(reads).toBe(1);
    expect(sent[0]!.fields.keep).toBe('["SKILL.md"]');
    expect(sent[0]!.files).toEqual({ 'scripts/run.sh': 'echo hi\necho bye\n' });
  });

  it('an uploaded file is sent as its own part; a removed file is neither kept nor sent', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await findEditor();
    expect(screen.getByRole('button', { name: /^scripts\/run\.sh/ }).textContent).toContain(
      'unchanged',
    );
    await user.click(screen.getByRole('button', { name: 'Remove scripts/run.sh' }));
    await user.type(screen.getByLabelText('Upload to folder'), 'assets');
    await user.upload(
      screen.getByLabelText('Upload files'),
      new File(['PNGDATA'], 'logo.png', { type: 'image/png' }),
    );
    expect(screen.getByRole('button', { name: /^assets\/logo\.png/ }).textContent).toContain(
      'uploaded',
    );
    await user.click(save());
    await screen.findByText('Saved: version 2');
    expect(sent[0]!.fields).toEqual({ baseVersion: '1', keep: '["SKILL.md"]' });
    expect(sent[0]!.files).toEqual({ 'assets/logo.png': 'PNGDATA' });
  });

  it('adding a file normalises its path and refuses an empty or taken one', async () => {
    signIn();
    setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await findEditor();
    const path = screen.getByLabelText('New file path');
    await user.click(screen.getByRole('button', { name: 'Add file' }));
    expect(await screen.findByText(strings.editor.pathRequired)).toBeTruthy();
    await user.type(path, './scripts//run.sh');
    await user.click(screen.getByRole('button', { name: 'Add file' }));
    expect(await screen.findByText(strings.editor.pathExists)).toBeTruthy();
    await user.clear(path);
    await user.type(path, 'docs/../x.md');
    await user.click(screen.getByRole('button', { name: 'Add file' }));
    expect(await screen.findByText(strings.editor.paths.dotSegment)).toBeTruthy();
    await user.clear(path);
    await user.type(path, 'docs\\notes.md');
    await user.click(screen.getByRole('button', { name: 'Add file' }));
    expect(screen.getByRole('button', { name: /^docs\/notes\.md/ }).textContent).toContain(
      'modified',
    );
  });

  it('a binary kept file is not editable', async () => {
    signIn();
    setupEdit(
      artifactView({
        current: published(1, {
          files: [
            { path: 'SKILL.md', size: 9, binary: false, sha256: 'a'.repeat(64) },
            { path: 'logo.png', size: 9, binary: true, sha256: 'b'.repeat(64) },
          ],
        }),
      }),
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    await findEditor();
    await user.click(screen.getByRole('button', { name: /^logo\.png/ }));
    expect(await screen.findByText(strings.editor.notEditable)).toBeTruthy();
  });

  it('a save into a review folder says "Submitted for review" and opens the skill', async () => {
    signIn();
    setupEdit(artifactView(), () =>
      answer(versionView({ number: null, state: 'pending', baseVersion: 1, publishedAt: null })),
    );
    const { user, router } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x');
    await user.click(save());
    expect(await screen.findByText('Submitted for review')).toBeTruthy();
    expect(screen.queryByText(/version null|version 0|^v0$/)).toBeNull();
    await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
  });

  it('with a pending version waiting, says the save replaces it', async () => {
    signIn();
    setupEdit(
      artifactView({
        hasPending: true,
        pending: versionView({ number: null, state: 'pending', baseVersion: 1 }),
      }),
    );
    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(strings.editor.replacesPending)).toBeTruthy();
  });

  it('a conflict offers the diff and saving over the latest version', async () => {
    signIn();
    let latest = 1;
    const v2 = artifactView({
      version: 2,
      current: published(2, {
        files: [
          { path: 'SKILL.md', size: 9, binary: false, sha256: 'c'.repeat(64) },
          { path: 'scripts/run.sh', size: 20, binary: false, sha256: 'a'.repeat(64) },
          { path: 'new.md', size: 3, binary: false, sha256: 'd'.repeat(64) },
        ],
      }),
    });
    const sent = setupEdit(
      () => (latest === 1 ? artifactView() : v2),
      (_, n) => {
        if (n === 1) {
          latest = 2;
          return errorResponse(409, 'version_conflict', 'base version 1 is not the current 2');
        }
        return answer(published(3));
      },
    );
    const { user, router } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'mine\n');
    await user.click(save());

    const card = await screen.findByRole('alert');
    expect(within(card).getByText(strings.editor.conflict(2))).toBeTruthy();
    expect(within(card).getByRole('link', { name: 'View changes' }).getAttribute('href')).toBe(
      `/skills/${SLUG}/diff?from=1&to=2`,
    );
    await user.click(within(card).getByRole('button', { name: 'Save over version 2' }));

    expect(await screen.findByText('Saved: version 3')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
    expect(sent[1]!.fields.baseVersion).toBe('2');
    // Ours kept, and the file version 2 added kept too.
    expect(JSON.parse(sent[1]!.fields.keep!)).toEqual(['scripts/run.sh', 'new.md']);
    expect(sent[1]!.files).toEqual({ 'SKILL.md': '# Deploy\nmine\n' });
  });

  it('saving over a version that lost a binary kept file lists it and sends nothing', async () => {
    signIn();
    let latest = 1;
    const files = [
      { path: 'SKILL.md', size: 9, binary: false, sha256: 'a'.repeat(64) },
      { path: 'logo.png', size: 9, binary: true, sha256: 'b'.repeat(64) },
    ];
    const v1 = artifactView({ current: published(1, { files }) });
    const v2 = artifactView({ version: 2, current: published(2, { files: [files[0]!] }) });
    const sent = setupEdit(
      () => (latest === 1 ? v1 : v2),
      () => {
        latest = 2;
        return errorResponse(409, 'version_conflict', 'conflict');
      },
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x');
    await user.click(save());
    const card = await screen.findByRole('alert');
    await user.click(within(card).getByRole('button', { name: 'Save over version 2' }));
    expect(await screen.findByText(strings.editor.conflictMissing(2, 'logo.png'))).toBeTruthy();
    expect(sent).toHaveLength(1);
  });

  it('editing a never-published skill rebuilds files from the pending diff and sends baseVersion 0', async () => {
    signIn();
    const pending = versionView({ number: null, state: 'pending', publishedAt: null });
    const diff: FileDiff[] = [
      {
        path: 'SKILL.md',
        status: 'added',
        patch: '--- SKILL.md\n+++ SKILL.md\n@@ -0,0 +1,1 @@\n+# Pending\n',
      },
      { path: 'logo.png', status: 'added', patch: null },
    ];
    const sent = setupEdit(
      artifactView({ version: null, current: null, entry: null, hasPending: true, pending }),
      () => answer(versionView({ number: null, state: 'pending', publishedAt: null })),
    );
    server.use(http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diff)));
    const { user } = renderWithApp(routes, { route: EDIT });
    const view = await findEditor();
    expect(view.state.doc.toString()).toBe('# Pending\n');
    expect(screen.getByText(strings.editor.reupload('logo.png'))).toBeTruthy();
    typeInEditor(view, 'more\n');
    await user.click(save());
    expect(await screen.findByText('Submitted for review')).toBeTruthy();
    expect(sent[0]!.fields).toEqual({ baseVersion: '0', keep: '[]' });
    expect(sent[0]!.files).toEqual({ 'SKILL.md': '# Pending\nmore\n' });
  });

  it('a cached diff of an older pending version is not where a never-published skill starts', async () => {
    signIn();
    const p1 = versionView({
      id: '00000000-0000-4000-8000-000000000301',
      number: null,
      state: 'pending',
      publishedAt: null,
    });
    const p2 = versionView({
      id: '00000000-0000-4000-8000-000000000302',
      number: null,
      state: 'pending',
      publishedAt: null,
    });
    let current = p1;
    let diffDelay = 0;
    setupEdit(() =>
      artifactView({
        version: null,
        current: null,
        entry: null,
        hasPending: true,
        pending: current,
      }),
    );
    server.use(
      http.get(`${VIEW_URL}/diff`, async () => {
        const body = addedSkill(current === p1 ? '# One' : '# Two');
        await delay(diffDelay);
        return HttpResponse.json(body);
      }),
    );
    // "View changes" caches the diff of P1; then P2 replaces it and its diff is slow to arrive.
    const { router } = renderWithApp(routes, { route: `/skills/${SLUG}/diff?from=0&to=pending` });
    expect(await screen.findByText('# One')).toBeTruthy();
    current = p2;
    diffDelay = 200;
    await act(() => router.navigate(EDIT));
    const view = await findEditor();
    expect(view.state.doc.toString()).toBe('# Two\n');
  });

  it('the re-upload notice can be dismissed', async () => {
    signIn();
    const pending = versionView({ number: null, state: 'pending', publishedAt: null });
    const diff: FileDiff[] = [
      {
        path: 'SKILL.md',
        status: 'added',
        patch: '--- SKILL.md\n+++ SKILL.md\n@@ -0,0 +1,1 @@\n+# Pending\n',
      },
      { path: 'logo.png', status: 'added', patch: null },
    ];
    setupEdit(
      artifactView({ version: null, current: null, entry: null, hasPending: true, pending }),
    );
    server.use(http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diff)));
    const { user } = renderWithApp(routes, { route: EDIT });
    await findEditor();
    const notice = screen.getByText(strings.editor.reupload('logo.png'));
    await user.click(screen.getByRole('button', { name: strings.editor.dismiss }));
    expect(notice.isConnected).toBe(false);
  });

  it('warns while the SKILL.md name differs from the slug', async () => {
    signIn();
    setupEdit(
      artifactView({
        entry: {
          path: 'SKILL.md',
          content: '---\nname: other\ndescription: d\n---\n',
          sha256: 'a'.repeat(64),
        },
      }),
    );
    renderWithApp(routes, { route: EDIT });
    const view = await findEditor();
    expect(await screen.findByText(strings.editor.nameMismatch('other', SLUG))).toBeTruthy();
    act(() => {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: `---\nname: ${SLUG}\n---\n` },
      });
    });
    await waitFor(() =>
      expect(screen.queryByText(strings.editor.nameMismatch('other', SLUG))).toBeNull(),
    );
  });

  it('saving over a version that lost a kept text file resends its bytes exactly', async () => {
    signIn();
    let latest = 1;
    const files = [
      { path: 'SKILL.md', size: 9, binary: false, sha256: 'a'.repeat(64) },
      { path: 'notes.md', size: 8, binary: false, sha256: 'b'.repeat(64) },
    ];
    const v1 = artifactView({ current: published(1, { files }) });
    const v2 = artifactView({ version: 2, current: published(2, { files: [files[0]!] }) });
    const bytes = new Uint8Array([0xef, 0xbb, 0xbf, 0x68, 0x69, 0x0d, 0x0a]); // BOM "hi" CRLF
    const parts: Record<string, Uint8Array>[] = [];
    common(() => (latest === 1 ? v1 : v2));
    server.use(
      http.get(`${VIEW_URL}/file`, () => new HttpResponse(bytes)),
      http.put(VIEW_URL, async ({ request }) => {
        const entries = [...(await request.formData()).entries()];
        const read = entries.map(async ([name, value]) =>
          typeof value === 'string' ? [] : [[name, new Uint8Array(await value.arrayBuffer())]],
        );
        parts.push(Object.fromEntries((await Promise.all(read)).flat()));
        if (parts.length === 1) {
          latest = 2;
          return errorResponse(409, 'version_conflict', 'conflict');
        }
        return answer(published(3));
      }),
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x');
    await user.click(save());
    const card = await screen.findByRole('alert');
    await user.click(within(card).getByRole('button', { name: 'Save over version 2' }));
    await screen.findByText('Saved: version 3');
    expect(parts[1]!['notes.md']).toEqual(bytes);
  });

  it('a never-published skill without a pending version starts from the template', async () => {
    signIn();
    setupEdit(artifactView({ version: null, current: null, entry: null }));
    renderWithApp(routes, { route: EDIT });
    expect((await findEditor()).state.doc.toString()).toBe(strings.editor.template(SLUG));
  });

  it('a file over 1 MiB is refused before any request', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await findEditor();
    await user.upload(
      screen.getByLabelText('Upload files'),
      new File([new Uint8Array(1_048_577)], 'big.bin'),
    );
    await user.click(save());
    expect(await screen.findByText('big.bin is larger than 1 MiB.')).toBeTruthy();
    expect(sent).toHaveLength(0);
  });

  it('a frontmatter refusal shows the server message', async () => {
    signIn();
    setupEdit(artifactView(), () =>
      errorResponse(422, 'invalid_frontmatter', 'frontmatter "description" is required'),
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x');
    await user.click(save());
    expect(await screen.findByText('frontmatter "description" is required')).toBeTruthy();
  });

  it('a member without canPublish sees "You cannot publish into this folder" and no form', async () => {
    signIn();
    setupEdit(artifactView(), undefined, [folderView({ canPublish: false })]);
    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText('You cannot publish into this folder')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
  });

  it('an archived skill says so before "cannot publish"', async () => {
    signIn();
    setupEdit(artifactView({ status: 'archived' }), undefined, [folderView({ canPublish: false })]);
    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(strings.editor.archived)).toBeTruthy();
    expect(screen.queryByText('You cannot publish into this folder')).toBeNull();
  });

  it('a skill in an archived folder is archived for the editor', async () => {
    signIn();
    setupEdit(artifactView(), undefined, [folderView({ status: 'archived' })]);
    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(strings.editor.archived)).toBeTruthy();
  });

  it('a draft survives a reload and is offered back', async () => {
    signIn();
    setupEdit();
    const first = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'draft me\n');
    await waitFor(() => expect(sessionStorage.getItem(draftKey('skill', SLUG))).not.toBeNull());
    first.unmount();

    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText('Unsaved draft restored')).toBeTruthy();
    expect((await findEditor()).state.doc.toString()).toBe('# Deploy\ndraft me\n');
  });

  it('a draft the browser refuses to store is reported', async () => {
    signIn();
    setupEdit();
    renderWithApp(routes, { route: EDIT });
    const view = await findEditor();
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });
    typeInEditor(view, 'x');
    expect(await screen.findByText(strings.editor.draftNotSaved)).toBeTruthy();
  });

  it('leaving with unsaved changes asks first', async () => {
    signIn();
    setupEdit();
    const { user, router } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x');
    await user.click(screen.getByRole('link', { name: 'Cancel' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Leave without saving?')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Leave' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
    expect(sessionStorage.getItem(draftKey('skill', SLUG))).toBeNull();
  });
});
