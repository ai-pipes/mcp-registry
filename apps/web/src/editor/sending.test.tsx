// What a person has when they send their text, and what is sent, is the same thing: over a version
// that was published meanwhile, while the request runs, and after they have left.
import type { ArtifactView, FileDiff, VersionView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { strings } from '@/strings.ts';
import { findEditor, pressEnter, typeInEditor } from '../../test/codemirror.ts';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { readMultipart } from '../../test/multipart.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { draftKey, loadDraft, unfreezeDrafts } from './draft.ts';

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
const waiting = versionView({
  id: '00000000-0000-4000-8000-000000000501',
  number: null,
  state: 'pending',
  baseVersion: 1,
  publishedAt: null,
  files: [file('SKILL.md', '1'), file('secret.md', '2'), file('logo.png', '3', true)],
});
const v1 = artifactView({
  hasPending: true,
  pending: waiting,
  current: versionView({ files: [file('SKILL.md', 'a')] }),
});
/** The waiting version was approved. */
const v2 = artifactView({ version: 2, current: versionView({ number: 2, files: waiting.files }) });
const line = (path: string, text: string): FileDiff => ({
  path,
  status: 'added',
  patch: `--- ${path}\n+++ ${path}\n@@ -0,0 +1,1 @@\n+${text}\n`,
});
const diff = [
  line('SKILL.md', '# Waiting'),
  line('secret.md', 'x'),
  { path: 'logo.png', status: 'added', patch: null },
];

const conflict = () => errorResponse(409, 'version_conflict', 'conflict');
const done = (version: VersionView = versionView({ number: 3 })) =>
  HttpResponse.json({ kind: 'skill', slug: SLUG, version });

/** Opens the page; `reply` answers the PUT number `n`, and `view` is what is read from then on. */
function open(
  route: string,
  reply: (n: number) => Response | Promise<Response>,
  views: { first?: ArtifactView; after?: ArtifactView } = {},
) {
  const sent: Awaited<ReturnType<typeof readMultipart>>[] = [];
  const now = () => (sent.length === 0 ? (views.first ?? v1) : (views.after ?? v2));
  server.use(
    ...artifactPageHandlers([folderView()]),
    http.get(VIEW_URL, () => HttpResponse.json(now())),
    http.get(`${VIEW_URL}/versions/1`, () => HttpResponse.json(v1.current)),
    http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diff)),
    http.put(VIEW_URL, async ({ request }) => {
      sent.push(await readMultipart(request));
      return reply(sent.length);
    }),
  );
  return { ...renderWithApp(routes, { route }), sent };
}

/** An answer that comes when it is told to. */
function slow() {
  let resolve: ((r: Response) => void) | undefined;
  const response = new Promise<Response>((r) => {
    resolve = r;
  });
  return { response, answer: (r: Response) => act(async () => resolve?.(r)) };
}

const text = async () => (await findEditor()).state.doc.toString();
const button = (name: string) => screen.getByRole('button', { name });
const message = () => screen.getByLabelText<HTMLTextAreaElement>('What changed');

beforeEach(() => {
  sessionStorage.clear();
  unfreezeDrafts();
});

describe('over a version that was published meanwhile', () => {
  it.each([
    ['at once', false],
    ['after a reload', true],
  ])('what the person removed is not taken from it, %s', async (_, reload) => {
    signIn();
    const first = open(WAITING, (n) => (n === 1 ? conflict() : done()));
    let { user, sent } = first;
    await findEditor();
    await user.click(button('Remove secret.md'));
    if (reload) {
      first.unmount();
      ({ user, sent } = open(WAITING, (n) => (n === 1 ? conflict() : done())));
      await findEditor();
    }
    expect(screen.queryByRole('button', { name: /^secret\.md/ })).toBeNull();
    await user.click(button('Publish'));
    await user.click(await screen.findByRole('button', { name: 'Publish over version 2' }));
    await waitFor(() => expect(sent).toHaveLength(2));
    // Nor the file that the page says goes missing: "logo.png".
    expect(sent[1]!.fields).toEqual({ baseVersion: '2', keep: '[]' });
    expect(Object.keys(sent[1]!.files)).toEqual(['SKILL.md']);
  });

  it('a file still to be uploaded again is not taken from it', async () => {
    signIn();
    // A draft of before: nothing tells what it began with.
    sessionStorage.setItem(
      KEY,
      JSON.stringify({
        user: 'u1',
        slug: SLUG,
        baseVersion: 1,
        message: '',
        files: [{ path: 'SKILL.md', kind: 'text', text: '# Mine\n', size: 7 }],
        reupload: ['logo.png'],
      }),
    );
    const { user, sent } = open(EDIT, (n) => (n === 1 ? conflict() : done()));
    expect(await text()).toBe('# Mine\n');
    await user.click(button('Publish'));
    await user.click(await screen.findByRole('button', { name: 'Publish over version 2' }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(JSON.parse(sent[1]!.fields.keep!)).toEqual(['secret.md']);
  });

  it('the draft stored before the request already stands on it', async () => {
    signIn();
    let stored = '';
    const first = open(WAITING, (n) => {
      if (n === 1) return conflict();
      stored = sessionStorage.getItem(KEY)!;
      return errorResponse(500, 'internal');
    });
    await findEditor();
    await first.user.click(button('Publish'));
    await first.user.click(await screen.findByRole('button', { name: 'Publish over version 2' }));
    await waitFor(() => expect(stored).not.toBe(''));
    first.unmount();
    // The browser went down with the request.
    sessionStorage.setItem(KEY, stored);
    open(EDIT, () => done(), { first: v2 });
    expect(await text()).toBe('# Waiting\n');
    expect(screen.getByText(/^You go on from/)).toBeTruthy();
    expect(screen.queryByText(/It was made from version 1/)).toBeNull();
  });
});

describe('while a request runs', () => {
  it('nothing can be changed; after a refusal everything can', async () => {
    signIn();
    const request = slow();
    const { user } = open(EDIT, () => request.response, { after: v1 });
    const editor = await findEditor();
    typeInEditor(editor, 'mine\n');
    await user.click(button('New file'));
    await user.type(await screen.findByLabelText('Path'), 'a.md');
    await user.click(button('Add the file'));
    await user.click(await screen.findByRole('button', { name: /^SKILL\.md/ }));
    await user.click(button('Publish'));
    await screen.findByRole('button', { name: 'Publishing…' });

    pressEnter(await findEditor());
    expect(await text()).toBe('# Deploy\nmine\n');
    await user.click(button('Remove a.md'));
    expect(screen.getByRole('button', { name: /^a\.md/ })).toBeTruthy();
    await user.click(button('New file'));
    await user.click(button('Upload'));
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.type(message(), 'late');
    expect(message().value).toBe('');
    expect(document.activeElement).toBe(message());

    await request.answer(errorResponse(422, 'invalid_frontmatter', 'no'));
    await screen.findByRole('button', { name: 'Publish' });
    expect(document.activeElement).toBe(message());
    await user.type(message(), 'now');
    expect(message().value).toBe('now');
    pressEnter(await findEditor());
    expect(await text()).toBe('\n# Deploy\nmine\n');
    await user.click(button('Remove a.md'));
    expect(screen.queryByRole('button', { name: /^a\.md/ })).toBeNull();
  });

  it('neither can the name and the folder of a new skill', async () => {
    signIn();
    const request = slow();
    server.use(
      ...artifactPageHandlers([folderView({ slug: 'ops', name: 'Ops' }), folderView()]),
      http.post('/api/artifacts/skill', () => request.response),
    );
    const { user } = renderWithApp(routes, { route: '/skills/new' });
    const folder = await screen.findByRole('combobox', { name: 'Folder' });
    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'Ops' }));
    const name = screen.getByLabelText<HTMLInputElement>('Name');
    await user.type(name, 'mine');
    await user.click(button('Publish'));
    await screen.findByRole('button', { name: 'Publishing…' });
    await user.type(name, '-late');
    expect(name.value).toBe('mine');
    expect(document.activeElement).toBe(name);
    // The list can be looked at.
    await user.click(folder);
    await user.click(await screen.findByRole('option', { name: 'General' }));
    expect(folder.textContent).toContain('Ops');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
    await request.answer(errorResponse(409, 'exists', 'x'));
    await screen.findByText(strings.editor.slugTaken);
    await user.type(name, '-2');
    expect(name.value).toBe('mine-2');
  });

  it('nor while the files of the old version are read to be sent over the new one', async () => {
    signIn();
    const request = slow();
    const both = versionView({ files: [file('SKILL.md', 'a'), file('notes.md', 'b')] });
    const { user, sent } = open(EDIT, (n) => (n === 1 ? conflict() : done()), {
      first: artifactView({ current: both }),
    });
    server.use(http.get(`${VIEW_URL}/file`, () => request.response));
    typeInEditor(await findEditor(), 'mine\n');
    await user.click(button('Publish'));
    await user.click(await screen.findByRole('button', { name: 'Publish over version 2' }));
    await user.type(message(), 'late');
    expect(message().value).toBe('');
    expect(sent).toHaveLength(1);
    await request.answer(new HttpResponse('notes'));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.files['notes.md']).toBe('notes');
  });

  it('given up while those files are read, the text is neither sent nor kept', async () => {
    signIn();
    const request = slow();
    const both = versionView({ files: [file('SKILL.md', 'a'), file('notes.md', 'b')] });
    const { user, sent, router } = open(EDIT, (n) => (n === 1 ? conflict() : done()), {
      first: artifactView({ current: both }),
    });
    server.use(http.get(`${VIEW_URL}/file`, () => request.response));
    typeInEditor(await findEditor(), 'mine\n');
    await user.click(button('Publish'));
    await user.click(await screen.findByRole('button', { name: 'Publish over version 2' }));
    await user.click(screen.getByRole('link', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: 'Leave' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
    await request.answer(new HttpResponse('notes'));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(sent).toHaveLength(1);
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });
});

it('a request that ends after the person has left and come back leaves the new edit alone', async () => {
  signIn();
  const request = slow();
  const { user, router } = open(EDIT, () => request.response, { after: v1 });
  typeInEditor(await findEditor(), 'first\n');
  await user.click(button('Publish'));
  await user.click(screen.getByRole('link', { name: 'Cancel' }));
  const dialog = await screen.findByRole('alertdialog');
  await user.click(within(dialog).getByRole('button', { name: 'Leave' }));
  await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
  await act(() => router.navigate(EDIT));
  typeInEditor(await findEditor(), 'second\n');
  await waitFor(() => expect(loadDraft(KEY, 'u1')).not.toBeNull());

  await request.answer(done());
  await screen.findByText('Version 3 published');
  expect(router.state.location.pathname).toBe(EDIT);
  expect(loadDraft(KEY, 'u1')?.files[0]?.text).toBe('# Deploy\nsecond\n');
});
