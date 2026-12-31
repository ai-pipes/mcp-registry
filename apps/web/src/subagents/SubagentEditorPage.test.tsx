import type { ArtifactView, FileDiff, FolderView, VersionView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { draftKey, saveDraft, textFile, unfreezeDrafts } from '@/editor/draft.ts';
import { strings } from '@/strings.ts';
import { findEditor, pressEnter, typeInEditor } from '../../test/codemirror.ts';
import {
  artifactSummary,
  artifactView,
  folderView,
  rejectedVersion,
  versionView,
} from '../../test/fixtures.ts';
import { readMultipart } from '../../test/multipart.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { serializeSubagentForm, type SubagentForm } from './subagentMd.ts';

const SLUG = 'reviewer';
const VIEW_URL = `/api/artifacts/subagent/${SLUG}`;
const EDIT = `/subagents/${SLUG}/edit`;
const WAITING = `${EDIT}?from=waiting`;
const ENTRY = 'SUBAGENT.md';
const KEY = draftKey('subagent', SLUG);
const t = strings.subagentEditor;
const e = strings.editor;

type Sent = { fields: Record<string, string>; files: Record<string, string> };

const form: SubagentForm = {
  name: SLUG,
  description: 'Reviews code.',
  model: 'inherit',
  tools: null,
  skills: [],
  body: 'Be strict.\n',
};
const CONTENT = serializeSubagentForm(form);

const version = (n: number | null, over: Partial<VersionView> = {}) =>
  versionView({
    id: `00000000-0000-4000-8000-00000000030${n ?? 0}`,
    number: n,
    name: SLUG,
    description: form.description,
    fields: { tools: null, model: 'inherit', skills: [] },
    files: [{ path: 'SUBAGENT.md', size: CONTENT.length, binary: false, sha256: 'a'.repeat(64) }],
    ...over,
  });

/** The subagent at version `n` (1 by default) whose SUBAGENT.md is `content`. */
function subagentView(n = 1, content = CONTENT, over: Partial<ArtifactView> = {}): ArtifactView {
  return artifactView({
    kind: 'subagent',
    slug: SLUG,
    name: SLUG,
    description: form.description,
    version: n,
    current: version(n),
    entry: { path: 'SUBAGENT.md', content, sha256: 'a'.repeat(64) },
    ...over,
  });
}

/** The diff from nothing of a version whose SUBAGENT.md is `content`; null: too large for one. */
const diffOf = (content: string | null): FileDiff[] => [
  content === null
    ? { path: 'SUBAGENT.md', status: 'added', patch: null, tooLarge: true }
    : {
        path: 'SUBAGENT.md',
        status: 'added',
        patch: `--- SUBAGENT.md\n+++ SUBAGENT.md\n@@ -0,0 +1,9 @@\n${content
          .split('\n')
          .slice(0, -1)
          .map((l) => `+${l}`)
          .join('\n')}\n`,
      },
];

/** A version that waits for review, made from version 1. */
const waiting = version(null, {
  state: 'pending',
  baseVersion: 1,
  publishedAt: null,
  files: [{ path: 'SUBAGENT.md', size: 9, binary: false, sha256: 'b'.repeat(64) }],
});

const answer = (v: VersionView) => HttpResponse.json({ kind: 'subagent', slug: SLUG, version: v });

/** Pages besides the artifact: folder rights, choices, active skills for the skills field. */
function common(folders: FolderView[] = [folderView()]) {
  server.use(
    ...artifactPageHandlers(folders),
    // One skill a page: the field must follow the cursor to offer the second.
    http.get('/api/artifacts/skill', ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.has('cursor')
          ? { artifacts: [artifactSummary({ slug: 'code-review', name: 'code-review' })] }
          : {
              artifacts: [artifactSummary({ slug: 'deploy-docker', name: 'deploy-docker' })],
              nextCursor: 'n',
            },
      ),
    ),
  );
}

/** The edit page of `reviewer`; every PUT is recorded and answered by `reply` (v2 by default). */
function setupEdit(
  view: ArtifactView | (() => ArtifactView) = subagentView(),
  reply: (sent: Sent, n: number) => Response | Promise<Response> = () => answer(version(2)),
  folder: FolderView = folderView(),
) {
  const sent: Sent[] = [];
  common([folder]);
  server.use(
    http.get(VIEW_URL, () => HttpResponse.json(typeof view === 'function' ? view() : view)),
    http.put(VIEW_URL, async ({ request }) => {
      const body = await readMultipart(request);
      sent.push(body);
      return reply(body, sent.length);
    }),
  );
  return sent;
}

const button = (name: string) => screen.getByRole('button', { name });
const whenToCall = () => screen.getByLabelText<HTMLTextAreaElement>('When to call it');
const anotherTool = () => screen.getByLabelText<HTMLInputElement>('Another tool');
const text = async () => (await findEditor()).state.doc.toString();
const save = () => screen.getByRole('button', { name: 'Publish' });

/** `aria-checked` of the radio button named `name`. */
const radio = (name: string) => screen.getByRole('radio', { name }).getAttribute('aria-checked');

/** `aria-checked` of the checkbox named `name`. */
const checked = (name: string) =>
  screen.getByRole('checkbox', { name }).getAttribute('aria-checked');

function replaceDoc(view: Awaited<ReturnType<typeof findEditor>>, doc: string) {
  act(() => {
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: doc } });
  });
}

beforeEach(() => {
  sessionStorage.clear();
  unfreezeDrafts();
});

describe('SubagentEditorPage: new subagent', () => {
  it('creating sends one SUBAGENT.md part built from the form, plus slug and folder', async () => {
    signIn();
    common([folderView({ slug: 'devops', name: 'DevOps' }), folderView()]);
    const sent: Sent[] = [];
    server.use(
      http.post('/api/artifacts/subagent', async ({ request }) => {
        sent.push(await readMultipart(request));
        return answer(version(1));
      }),
      http.get(VIEW_URL, () => HttpResponse.json(subagentView())),
    );
    const { user, router } = renderWithApp(routes, { route: '/subagents/new' });
    await user.click(await screen.findByRole('combobox', { name: 'Folder' }));
    await user.click(await screen.findByRole('option', { name: 'General' }));
    await user.type(screen.getByLabelText('Name'), SLUG);
    await user.type(screen.getByLabelText('When to call it'), form.description);
    typeInEditor(await findEditor(), form.body);
    await user.click(save());

    expect(await screen.findByText(t.created)).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe(`/subagents/${SLUG}`));
    expect(sent).toHaveLength(1);
    expect(sent[0]!.fields).toEqual({ slug: SLUG, folder: 'general' });
    expect(sent[0]!.files).toEqual({ 'SUBAGENT.md': CONTENT });
    expect(sessionStorage.getItem(draftKey('subagent'))).toBeNull();
  });

  it('picking skills puts them in the frontmatter', async () => {
    signIn();
    common();
    const sent: Sent[] = [];
    server.use(
      http.post('/api/artifacts/subagent', async ({ request }) => {
        sent.push(await readMultipart(request));
        return answer(version(1));
      }),
      http.get(VIEW_URL, () => HttpResponse.json(subagentView())),
    );
    const { user } = renderWithApp(routes, { route: '/subagents/new' });
    await user.type(await screen.findByLabelText('Name'), SLUG);
    await user.type(screen.getByLabelText('When to call it'), form.description);
    await user.click(screen.getByRole('combobox', { name: 'Skills it loads' }));
    await user.click(await screen.findByRole('option', { name: 'code-review' }));
    // The first closes the list, the second finds it closed.
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
    await user.keyboard('{Escape}');
    expect(screen.getByRole('button', { name: 'Remove code-review' })).toBeTruthy();
    await user.click(save());
    await screen.findByText(t.created);
    expect(sent[0]!.files['SUBAGENT.md']).toBe(
      serializeSubagentForm({ ...form, body: '', skills: ['code-review'] }),
    );
  });
});

describe('SubagentEditorPage: editing', () => {
  it('publishing sends baseVersion and keep [] with the edited SUBAGENT.md', async () => {
    signIn();
    const sent = setupEdit();
    const { user, router } = renderWithApp(routes, { route: EDIT });
    const description = await screen.findByLabelText<HTMLTextAreaElement>('When to call it');
    expect(description.value).toBe(form.description);
    await user.type(description, ' Strictly.');
    await user.click(save());

    expect(await screen.findByText('Version 2 published')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe(`/subagents/${SLUG}`));
    expect(sent[0]!.fields).toEqual({ baseVersion: '1', keep: '[]' });
    expect(sent[0]!.files).toEqual({
      'SUBAGENT.md': serializeSubagentForm({ ...form, description: 'Reviews code. Strictly.' }),
    });
  });

  it('SUBAGENT.md → Form with an unknown key stays on the text and says why', async () => {
    signIn();
    setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await screen.findByLabelText('When to call it');
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    const raw = await findEditor();
    expect(raw.state.doc.toString()).toBe(CONTENT);
    replaceDoc(raw, `---\nname: ${SLUG}\ndescription: d\ncolor: red\n---\n`);
    await user.click(screen.getByRole('tab', { name: 'Form' }));

    expect(await screen.findByText(t.cannotSwitch('unknown frontmatter key "color"'))).toBeTruthy();
    expect(screen.getByRole('tab', { name: ENTRY }).getAttribute('aria-selected')).toBe('true');
    expect(screen.queryByLabelText('When to call it')).toBeNull();
  });

  it('SUBAGENT.md → Form reads comma-separated tools and skills; the text is saved as written', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await screen.findByLabelText('When to call it');
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    const pasted = `---\nname: ${SLUG}\ndescription: d\ntools: Read, Grep, mcp__srv__do\nskills: code-review, deploy-docker\n---\nBe strict.\n`;
    replaceDoc(await findEditor(), pasted);
    await user.click(screen.getByRole('tab', { name: 'Form' }));

    expect(await screen.findByLabelText('When to call it')).toBeTruthy();
    expect(radio('Only the chosen ones')).toBe('true');
    expect(checked('Read')).toBe('true');
    expect(checked('Grep')).toBe('true');
    expect(checked('Bash')).toBe('false');
    expect(screen.getByRole('button', { name: 'Remove mcp__srv__do' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Remove code-review' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Remove deploy-docker' })).toBeTruthy();
    await user.click(save());

    await screen.findByText('Version 2 published');
    expect(sent[0]!.files['SUBAGENT.md']).toBe(pasted);
  });

  it('a stored SUBAGENT.md with comma-separated tools opens in the form; an edit writes a list', async () => {
    signIn();
    const stored = `---\nname: ${SLUG}\ndescription: d\ntools: Read, Grep\n---\nBe strict.\n`;
    const sent = setupEdit(subagentView(1, stored));
    const { user } = renderWithApp(routes, { route: EDIT });
    await screen.findByLabelText('When to call it');
    expect(screen.getByRole('tab', { name: 'Form' }).getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('checkbox', { name: 'Grep' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    await user.click(screen.getByRole('checkbox', { name: 'Bash' }));
    await user.click(save());

    await screen.findByText('Version 2 published');
    expect(sent[0]!.files['SUBAGENT.md']).toBe(
      serializeSubagentForm({ ...form, description: 'd', tools: ['Read', 'Grep', 'Bash'] }),
    );
  });

  it('"Another tool" adds several tools separated by commas and refuses a repeated one', async () => {
    signIn();
    setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('radio', { name: 'Only the chosen ones' }));
    const other = screen.getByLabelText('Another tool');
    await user.type(other, 'mcp__srv__a, mcp__srv__a');
    await user.click(screen.getByRole('button', { name: 'Add' }));
    expect(await screen.findByText(t.toolTwice)).toBeTruthy();
    await user.clear(other);
    await user.type(other, 'mcp__srv__a,,Read');
    await user.click(screen.getByRole('button', { name: 'Add' }));
    expect(await screen.findByText(t.toolInvalid)).toBeTruthy();
    await user.clear(other);
    await user.type(other, 'mcp__srv__a, Glob');
    await user.click(screen.getByRole('button', { name: 'Add' }));
    expect(screen.getByRole('button', { name: 'Remove mcp__srv__a' })).toBeTruthy();
    expect(screen.getByRole('checkbox', { name: 'Glob' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    expect(screen.queryByText(t.toolInvalid)).toBeNull();
  });

  it('"Another tool" refuses a lowercase name and accepts mcp__srv__do', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('radio', { name: 'Only the chosen ones' }));
    const other = screen.getByLabelText('Another tool');
    await user.type(other, 'read');
    await user.click(screen.getByRole('button', { name: 'Add' }));
    expect(await screen.findByText(t.toolInvalid)).toBeTruthy();
    await user.clear(other);
    await user.type(other, 'mcp__srv__do');
    await user.click(screen.getByRole('button', { name: 'Add' }));
    expect(screen.getByRole('button', { name: 'Remove mcp__srv__do' })).toBeTruthy();
    expect(screen.queryByText(t.toolInvalid)).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: 'Read' }));
    await user.click(save());

    await screen.findByText('Version 2 published');
    expect(sent[0]!.files['SUBAGENT.md']).toBe(
      serializeSubagentForm({ ...form, tools: ['mcp__srv__do', 'Read'] }),
    );
  });

  it('a save into a review folder says "Sent for review"', async () => {
    signIn();
    setupEdit(
      subagentView(),
      () => answer(version(null, { state: 'pending', baseVersion: 1, publishedAt: null })),
      folderView({ review: 'required' }),
    );
    const { user, router } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('When to call it'), '!');
    await user.click(button('Send for review'));
    expect(await screen.findByText('Sent for review')).toBeTruthy();
    expect(screen.queryByText(/version null|version 0|^v0$/)).toBeNull();
    await waitFor(() => expect(router.state.location.pathname).toBe(`/subagents/${SLUG}`));
  });

  it('SUBAGENT.md over 64 KiB is refused before any request', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    typeInEditor(await findEditor(), 'x'.repeat(65_536));
    await user.click(save());
    expect(await screen.findByText(strings.editor.limits.subagent)).toBeTruthy();
    expect(sent).toHaveLength(0);
  });

  it('a concurrent edit: "Drop my text" asks, and opens the version that was published', async () => {
    signIn();
    let latest = 1;
    const v2 = serializeSubagentForm({ ...form, description: 'Changed elsewhere.' });
    const sent = setupEdit(
      () => (latest === 1 ? subagentView() : subagentView(2, v2)),
      (_, n) => {
        if (n === 1) {
          latest = 2;
          return errorResponse(409, 'version_conflict', 'base version 1 is not the current 2');
        }
        return answer(version(3));
      },
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('When to call it'), ' Mine.');
    await user.click(save());

    const bar = await screen.findByRole('alert');
    expect(within(bar).getByText(e.conflict(2))).toBeTruthy();
    expect(within(bar).getByRole('link', { name: 'What changed' }).getAttribute('href')).toBe(
      `/subagents/${SLUG}/diff?from=1&to=2`,
    );
    await user.click(within(bar).getByRole('button', { name: 'Drop my text' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Drop your changes?' });
    expect(within(dialog).getByText(e.drop.again.published)).toBeTruthy();
    expect(whenToCall().value).toBe('Reviews code. Mine.');
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    await waitFor(() => expect(whenToCall().value).toBe('Changed elsewhere.'));
    expect(screen.queryByText(e.conflict(2))).toBeNull();
    expect(sessionStorage.getItem(KEY)).toBeNull();
    await user.type(whenToCall(), '!');
    await user.click(save());
    await screen.findByText('Version 3 published');
    expect(sent[1]!.fields.baseVersion).toBe('2');
  });

  it.each([
    ['Publish over version 2', folderView()],
    ['Send over version 2', folderView({ review: 'required' })],
  ])('"%s" sends the same text on top of 2', async (name, folder) => {
    signIn();
    let latest = 1;
    const sent = setupEdit(
      () => (latest === 1 ? subagentView() : subagentView(2)),
      (_, n) => {
        if (n === 1) {
          latest = 2;
          return errorResponse(409, 'version_conflict', 'conflict');
        }
        return answer(version(3));
      },
      folder,
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('When to call it'), ' Mine.');
    await user.click(screen.getByRole('button', { name: /^(Publish|Send for review)$/ }));
    await user.click(await screen.findByRole('button', { name }));
    await screen.findByText('Version 3 published');
    expect(sent[1]!.fields).toEqual({ baseVersion: '2', keep: '[]' });
    expect(sent[1]!.files).toEqual(sent[0]!.files);
  });

  it('a never-published subagent starts from its pending diff with baseVersion 0', async () => {
    signIn();
    const pending = version(null, { state: 'pending', publishedAt: null });
    const sent = setupEdit(
      subagentView(1, CONTENT, { version: null, current: null, entry: null, pending }),
      () => answer(version(null, { state: 'pending', publishedAt: null })),
    );
    server.use(http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diffOf(CONTENT))));
    const { user } = renderWithApp(routes, { route: EDIT });
    const description = await screen.findByLabelText<HTMLTextAreaElement>('When to call it');
    expect(description.value).toBe(form.description);
    await user.type(description, '!');
    await user.click(save());
    await screen.findByText('Sent for review');
    expect(sent[0]!.fields).toEqual({ baseVersion: '0', keep: '[]' });
  });

  it('a draft survives a reload and is offered back', async () => {
    signIn();
    setupEdit();
    const first = renderWithApp(routes, { route: EDIT });
    await first.user.type(await screen.findByLabelText('When to call it'), ' Draft.');
    await waitFor(() => expect(sessionStorage.getItem(draftKey('subagent', SLUG))).not.toBeNull());
    first.unmount();

    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(e.draftRestored)).toBeTruthy();
    expect(screen.getByLabelText<HTMLTextAreaElement>('When to call it').value).toBe(
      'Reviews code. Draft.',
    );
  });

  it('counts the description in characters (code points), not UTF-16 units', async () => {
    signIn();
    setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    const description = await screen.findByLabelText<HTMLTextAreaElement>('When to call it');
    await user.clear(description);
    await user.click(description);
    await user.paste('😀'.repeat(1024)); // 2048 UTF-16 units
    expect(Array.from(description.value)).toHaveLength(1024);
    expect(screen.queryByText(t.descriptionTooLong(1024))).toBeNull();
    expect(save().getAttribute('aria-disabled')).not.toBe('true');
    await user.paste('😀');
    expect(await screen.findByText(t.descriptionTooLong(1024))).toBeTruthy();
    expect(save().getAttribute('aria-disabled')).toBe('true');
  });

  it('a member without canPublish sees "You cannot publish into this folder"', async () => {
    signIn();
    setupEdit();
    server.use(...artifactPageHandlers([folderView({ canPublish: false })]));
    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(strings.editor.cannotPublish)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^(Publish|Save|Send)/ })).toBeNull();
  });
});

const EXOTIC = [
  [
    'a comma-separated list, a comment',
    '---\n# ours\nname: reviewer\ndescription: d\ntools: Read, Grep\n---\nBe strict.\n',
  ],
  ['CRLF line ends', '---\r\nname: reviewer\r\ndescription: d\r\n---\r\nBe strict.\r\n'],
  ['no last line end, a lone CR', '---\nname: reviewer\ndescription: d\n---\na\rb\n\nc'],
] as const;

describe('SubagentEditorPage: one text', () => {
  it.each(EXOTIC)('looking at both views changes nothing: %s', async (_, stored) => {
    signIn();
    const sent = setupEdit(subagentView(1, stored));
    const { user, router } = renderWithApp(routes, { route: EDIT });
    await screen.findByLabelText('When to call it');
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    await findEditor();
    await user.click(screen.getByRole('tab', { name: 'Form' }));
    await screen.findByLabelText('When to call it');
    await user.click(save());
    await screen.findByText('Version 2 published');
    expect(sent[0]!.files[ENTRY]).toBe(stored);
    expect(router.state.location.pathname).toBe(`/subagents/${SLUG}`);
  });

  it.each(EXOTIC)('nor does leaving ask then: %s', async (_, stored) => {
    signIn();
    setupEdit(subagentView(1, stored));
    const { user, router } = renderWithApp(routes, { route: EDIT });
    await screen.findByLabelText('When to call it');
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    await user.click(screen.getByRole('tab', { name: 'Form' }));
    await user.click(screen.getByRole('link', { name: 'Cancel' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/subagents/${SLUG}`));
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('the reason goes once the text is changed, and shows hidden characters', async () => {
    signIn();
    setupEdit(subagentView(1, `---\nname: ${SLUG}\ndescription: d\n"a\\u202Eb": 1\n---\n`));
    renderWithApp(routes, { route: EDIT });
    const why = await screen.findByText(/^The form cannot show this text:/);
    expect(why.textContent).toContain('unknown frontmatter key "aU+202Eb"');
    expect(screen.getByRole('tab', { name: ENTRY }).getAttribute('aria-selected')).toBe('true');
    typeInEditor(await findEditor(), 'x');
    expect(screen.queryByText(/^The form cannot show this text:/)).toBeNull();
  });

  it('another name in the text is told of in both views', async () => {
    signIn();
    setupEdit(subagentView(1, serializeSubagentForm({ ...form, name: 'other' })));
    const { user } = renderWithApp(routes, { route: EDIT });
    const warning = `name in SUBAGENT.md is "other", not "${SLUG}": the server will refuse it.`;
    expect(await screen.findByText(warning)).toBeTruthy();
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    expect(screen.getByText(warning)).toBeTruthy();
    await user.click(screen.getByRole('tab', { name: 'Form' }));
    // A change of the form writes the name of the page.
    await user.type(await screen.findByLabelText('When to call it'), '!');
    expect(screen.queryByText(warning)).toBeNull();
  });

  it('the model has a readable name and is stored as before', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    const model = await screen.findByRole('combobox', { name: 'Model' });
    expect(model.textContent).toContain('Same as the main agent');
    await user.click(model);
    await user.click(await screen.findByRole('option', { name: 'Opus' }));
    await user.click(save());
    await screen.findByText('Version 2 published');
    expect(sent[0]!.files[ENTRY]).toBe(serializeSubagentForm({ ...form, model: 'opus' }));
  });

  it('is said to be installed, never to be given to agents', async () => {
    signIn();
    setupEdit();
    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText('It can be installed at once.')).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/agents (can )?get/i);
  });
});

describe('SubagentEditorPage: tools', () => {
  const withTools = serializeSubagentForm({ ...form, tools: ['Read', 'mcp__srv__a'] });

  it('the choice survives "All tools" and the other view', async () => {
    signIn();
    const sent = setupEdit(subagentView(1, withTools));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('radio', { name: 'All tools' }));
    expect(screen.queryByRole('checkbox')).toBeNull();
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    expect(await text()).toBe(CONTENT);
    await user.click(screen.getByRole('tab', { name: 'Form' }));
    await user.click(await screen.findByRole('radio', { name: 'Only the chosen ones' }));
    expect(checked('Read')).toBe('true');
    expect(button('Remove mcp__srv__a')).toBeTruthy();
    await user.click(save());
    await screen.findByText('Version 2 published');
    expect(sent[0]!.files[ENTRY]).toBe(withTools);
  });

  it('none chosen: the reason is on the page and the button is off', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('radio', { name: 'Only the chosen ones' }));
    const why = screen.getByText('Choose at least one tool, or let it use all of them');
    expect(anotherTool().getAttribute('aria-describedby')).toContain(why.id);
    await user.click(save());
    expect(sent).toHaveLength(0);
    await user.click(screen.getByRole('checkbox', { name: 'Read' }));
    expect(screen.queryByText(t.toolsRequired)).toBeNull();
    await user.click(save());
    await screen.findByText('Version 2 published');
  });

  it.each([
    ['read', t.toolInvalid],
    ['Glob,', t.toolInvalid],
    ['Read', t.toolDuplicate],
    ['Glob, Glob', t.toolTwice],
  ])('refuses "%s" under the field and keeps it', async (typed, why) => {
    signIn();
    setupEdit(subagentView(1, withTools));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Another tool'), `${typed}{Enter}`);
    const refusal = screen.getByText(why);
    expect(anotherTool().value).toBe(typed);
    expect(anotherTool().getAttribute('aria-describedby')).toContain(refusal.id);
    expect(checked('Glob')).toBe('false');
  });

  it('one that is typed but not added stops the sending, and the focus goes there', async () => {
    signIn();
    const sent = setupEdit(subagentView(1, withTools));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Another tool'), 'mcp__srv__b');
    await user.click(save());
    const why = screen.getByText(t.toolNotAdded);
    expect(anotherTool().getAttribute('aria-describedby')).toContain(why.id);
    expect(document.activeElement).toBe(anotherTool());
    expect(anotherTool().value).toBe('mcp__srv__b');
    expect(sent).toHaveLength(0);

    await user.click(button('Add'));
    expect(screen.queryByText(t.toolNotAdded)).toBeNull();
    await user.click(save());
    await screen.findByText('Version 2 published');
    expect(sent[0]!.files[ENTRY]).toBe(
      serializeSubagentForm({ ...form, tools: ['Read', 'mcp__srv__a', 'mcp__srv__b'] }),
    );
  });

  it('nor does it go out of sight with the form', async () => {
    signIn();
    setupEdit(subagentView(1, withTools));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Another tool'), 'mcp__srv__b');
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    expect(screen.getByText(t.toolNotAdded)).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Form' }).getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(anotherTool());
    await user.clear(anotherTool());
    await user.click(screen.getByRole('tab', { name: ENTRY }));
    expect(await text()).toBe(withTools);
  });

  it('leaving with it asks, and it is back after a reload, with nothing chosen yet', async () => {
    signIn();
    setupEdit();
    const first = renderWithApp(routes, { route: EDIT });
    await first.user.click(await screen.findByRole('radio', { name: 'Only the chosen ones' }));
    await first.user.type(anotherTool(), 'mcp__srv__b');
    await first.user.click(screen.getByRole('link', { name: 'Cancel' }));
    const dialog = await screen.findByRole('alertdialog', { name: e.leaveUnsent.title });
    await first.user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    first.unmount();

    renderWithApp(routes, { route: EDIT });
    expect((await screen.findByLabelText<HTMLInputElement>('Another tool')).value).toBe(
      'mcp__srv__b',
    );
    expect(screen.getByText(t.toolsRequired)).toBeTruthy();
    expect(screen.getByText(e.draftRestored)).toBeTruthy();
  });

  it('a refusal goes with the choice it was about; the typed text stays', async () => {
    signIn();
    setupEdit(subagentView(1, withTools));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Another tool'), 'Read{Enter}');
    expect(screen.getByText(t.toolDuplicate)).toBeTruthy();
    await user.click(screen.getByRole('checkbox', { name: 'Read' }));
    expect(screen.queryByText(t.toolDuplicate)).toBeNull();
    expect(anotherTool().getAttribute('aria-invalid')).toBeNull();
    expect(anotherTool().value).toBe('Read');
  });

  it('that none is chosen is said beside a refusal, too', async () => {
    signIn();
    setupEdit(subagentView(1, serializeSubagentForm({ ...form, tools: ['Read'] })));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Another tool'), 'read{Enter}');
    await user.click(screen.getByRole('checkbox', { name: 'Read' }));
    expect(screen.getByText(t.toolsRequired)).toBeTruthy();
    expect(screen.queryByText(t.toolInvalid)).toBeNull();
    await user.type(anotherTool(), '{Enter}');
    const described = anotherTool().getAttribute('aria-describedby');
    for (const why of [t.toolsRequired, t.toolInvalid]) {
      expect(described).toContain(screen.getByText(why).id);
    }
  });

  it('what "All tools" sets aside is back after a reload', async () => {
    signIn();
    setupEdit();
    const first = renderWithApp(routes, { route: EDIT });
    await first.user.click(await screen.findByRole('radio', { name: 'Only the chosen ones' }));
    await first.user.click(screen.getByRole('checkbox', { name: 'Grep' }));
    await first.user.type(anotherTool(), 'mcp__srv__b');
    await first.user.click(screen.getByRole('radio', { name: 'All tools' }));
    first.unmount();

    const { user } = renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(e.draftRestored)).toBeTruthy();
    expect(radio('All tools')).toBe('true');
    await user.click(screen.getByRole('radio', { name: 'Only the chosen ones' }));
    expect(checked('Grep')).toBe('true');
    expect(anotherTool().value).toBe('mcp__srv__b');
  });

  it('a typed tool stops nothing while "All tools" holds', async () => {
    signIn();
    const sent = setupEdit(subagentView(1, withTools));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Another tool'), 'mcp__srv__b');
    await user.click(screen.getByRole('radio', { name: 'All tools' }));
    await user.click(save());
    await screen.findByText('Version 2 published');
    expect(sent[0]!.files[ENTRY]).toBe(CONTENT);
  });

  it('removed, one hands the focus over', async () => {
    signIn();
    setupEdit(subagentView(1, withTools));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('button', { name: 'Remove mcp__srv__a' }));
    expect(screen.queryByRole('button', { name: 'Remove mcp__srv__a' })).toBeNull();
    expect(document.activeElement).toBe(anotherTool());
  });

  it('what cannot be sent is not sent over a newer version either', async () => {
    signIn();
    let latest = 1;
    const sent = setupEdit(
      () => (latest === 1 ? subagentView() : subagentView(2)),
      () => {
        latest = 2;
        return errorResponse(409, 'version_conflict', 'conflict');
      },
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('When to call it'), '!');
    await user.click(save());
    const over = await screen.findByRole('button', { name: 'Publish over version 2' });
    await user.click(screen.getByRole('radio', { name: 'Only the chosen ones' }));
    await user.click(over);
    expect(document.activeElement).toBe(anotherTool());
    await user.type(anotherTool(), 'mcp__srv__b');
    await user.click(screen.getByRole('checkbox', { name: 'Read' }));
    await user.click(over);
    expect(screen.getByText(t.toolNotAdded)).toBeTruthy();
    expect(screen.getByText(e.conflict(2))).toBeTruthy();
    expect(sent).toHaveLength(1);
  });
});

describe('SubagentEditorPage: skills it loads', () => {
  it('says that none match only when they are known', async () => {
    signIn();
    setupEdit();
    let answerSkills: ((r: Response) => void) | undefined;
    const skills = new Promise<Response>((resolve) => {
      answerSkills = resolve;
    });
    server.use(http.get('/api/artifacts/skill', () => skills));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('combobox', { name: 'Skills it loads' }));
    expect(await screen.findByText(strings.common.loading)).toBeTruthy();
    expect(screen.queryByText(t.skillsNone)).toBeNull();
    await act(async () => answerSkills?.(HttpResponse.json({ artifacts: [] })));
    expect(await screen.findByText(t.skillsNone)).toBeTruthy();
  });

  it('takes no more than 20', async () => {
    signIn();
    const skills = Array.from({ length: 20 }, (_, i) => `skill-${i}`);
    setupEdit(subagentView(1, serializeSubagentForm({ ...form, skills })));
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('combobox', { name: 'Skills it loads' }));
    expect(await screen.findAllByRole('option')).toHaveLength(20);
    expect(screen.queryByRole('option', { name: 'code-review' })).toBeNull();
    expect(screen.getByText(t.skillsFull(20))).toBeTruthy();
  });
});

it('nothing of the form can be changed while it is sent; after a refusal everything can', async () => {
  signIn();
  let reply: ((r: Response) => void) | undefined;
  const stored = serializeSubagentForm({
    ...form,
    tools: ['Read', 'mcp__srv__a'],
    skills: ['code-review'],
  });
  setupEdit(
    subagentView(1, stored),
    () =>
      new Promise<Response>((resolve) => {
        reply = resolve;
      }),
  );
  const { user } = renderWithApp(routes, { route: EDIT });
  await screen.findByLabelText('When to call it');
  await user.click(save());
  await screen.findByRole('button', { name: 'Publishing…' });

  await user.type(whenToCall(), 'late');
  await user.click(screen.getByRole('checkbox', { name: 'Bash' }));
  await user.click(button('Remove mcp__srv__a'));
  await user.click(button('Remove code-review'));
  await user.type(anotherTool(), 'Glob{Enter}');
  await user.click(screen.getByRole('radio', { name: 'All tools' }));
  pressEnter(await findEditor());
  await user.click(screen.getByRole('combobox', { name: 'Model' }));
  await user.click(await screen.findByRole('option', { name: 'Opus' }));
  await user.keyboard('{Escape}');
  await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
  expect(anotherTool().value).toBe('');
  await user.click(screen.getByRole('tab', { name: ENTRY }));
  pressEnter(await findEditor());
  expect(await text()).toBe(stored);
  await user.click(screen.getByRole('tab', { name: 'Form' }));

  await waitFor(() => expect(reply).toBeDefined());
  await act(async () => reply?.(errorResponse(422, 'invalid_frontmatter', 'no')));
  await screen.findByRole('button', { name: 'Publish' });
  await user.click(screen.getByRole('checkbox', { name: 'Bash' }));
  expect(checked('Bash')).toBe('true');
  await user.click(button('Remove code-review'));
  expect(screen.queryByRole('button', { name: 'Remove code-review' })).toBeNull();
});

const withWaiting = (over: Partial<ArtifactView> = {}) =>
  subagentView(1, CONTENT, { hasPending: true, pending: waiting, ...over });

describe('SubagentEditorPage: the version that waits', () => {
  const THEIRS = serializeSubagentForm({ ...form, description: 'Waits.' });
  const unpublished = { version: null, current: null, entry: null };
  const reviewed = folderView({ review: 'required' });

  function open(
    route: string,
    shown: ArtifactView | (() => ArtifactView) = withWaiting(),
    diff: string | null = THEIRS,
  ) {
    signIn();
    const sent = setupEdit(shown, () => answer(waiting), reviewed);
    server.use(http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diffOf(diff))));
    return { sent, ...renderWithApp(routes, { route }) };
  }

  it('is told of, and "Continue from it" sends its text over the published one', async () => {
    const { user, router, sent } = open(EDIT);
    expect((await screen.findByLabelText<HTMLTextAreaElement>('When to call it')).value).toBe(
      form.description,
    );
    expect(screen.getByText('Your version from Dec 1 waits for review')).toBeTruthy();
    await user.click(button('Continue from it'));
    expect(await screen.findByText(e.from.waiting)).toBeTruthy();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(whenToCall().value).toBe('Waits.');
    expect(router.state.location.search).toBe('?from=waiting');
    await user.click(button('Send for review'));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.fields).toEqual({ baseVersion: '1', keep: '[]' });
    expect(sent[0]!.files).toEqual({ [ENTRY]: THEIRS });
  });

  it('"Continue from it" asks when there are changes; a typed tool is one', async () => {
    const content = serializeSubagentForm({ ...form, tools: ['Read'] });
    const { user } = open(
      EDIT,
      withWaiting({ entry: { path: ENTRY, content, sha256: 'a'.repeat(64) } }),
    );
    await user.type(await screen.findByLabelText('Another tool'), 'mcp__srv__b');
    await user.click(button('Continue from it'));
    const dialog = await screen.findByRole('alertdialog', { name: 'Drop your changes?' });
    expect(anotherTool().value).toBe('mcp__srv__b');
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    expect(await screen.findByText(e.from.waiting)).toBeTruthy();
    expect(whenToCall().value).toBe('Waits.');
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('made from an older version says so; sent over a newer one, no more', async () => {
    let latest = 2;
    const { user, sent } = open(WAITING, () =>
      withWaiting({ version: latest, current: version(latest) }),
    );
    expect(
      await screen.findByText(/It was made from version 1, and version 2 is published now\./),
    ).toBeTruthy();
    server.use(
      http.put(VIEW_URL, async ({ request }) => {
        sent.push(await readMultipart(request));
        latest = 3;
        return sent.length === 1
          ? errorResponse(409, 'version_conflict', 'conflict')
          : errorResponse(500, 'internal');
      }),
    );
    await user.click(button('Send for review'));
    await user.click(await screen.findByRole('button', { name: 'Send over version 3' }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.fields).toEqual({ baseVersion: '3', keep: '[]' });
    await screen.findByRole('button', { name: 'Send for review' });
    expect(screen.getByText(/^You go on from/)).toBeTruthy();
    expect(screen.queryByText(/It was made from version/)).toBeNull();
  });

  it('too large to compare opens no empty editor: the published version is offered', async () => {
    const { user, router } = open(WAITING, withWaiting(), null);
    expect(await screen.findByText(e.other.waiting.lost)).toBeTruthy();
    expect(screen.queryByRole('tab')).toBeNull();
    expect(screen.queryByRole('button', { name: e.lostTemplate })).toBeNull();
    await user.click(button('Start from version 1 instead'));
    expect((await screen.findByLabelText<HTMLTextAreaElement>('When to call it')).value).toBe(
      form.description,
    );
    expect(router.state.location.search).toBe('');
    expect(document.activeElement).not.toBe(document.body);
  });

  it('too large to compare, with nothing published: the template is offered', async () => {
    const { user, sent } = open(EDIT, withWaiting(unpublished), null);
    await user.click(await screen.findByRole('button', { name: 'Start from the template' }));
    expect((await screen.findByLabelText<HTMLTextAreaElement>('When to call it')).value).toBe('');
    // What is sent takes the place of the one that waits, and the page says so.
    expect(screen.getByText(/What you send replaces the waiting version\.$/)).toBeTruthy();
    await user.type(whenToCall(), form.description);
    await user.click(button('Send for review'));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.fields).toEqual({ baseVersion: '0', keep: '[]' });
    expect(sent[0]!.files).toEqual({ [ENTRY]: serializeSubagentForm({ ...form, body: '' }) });
  });

  it.each([
    ['nothing published', EDIT, unpublished, 'Start from the template'],
    ['asked for by the address', WAITING, {}, 'Start from version 1 instead'],
  ])('too large to compare, "Drop them" drops the draft: %s', async (_, route, over, offer) => {
    saveDraft(KEY, {
      user: 'u1',
      slug: SLUG,
      baseVersion: over === unpublished ? 0 : 1,
      message: '',
      files: [textFile(ENTRY, serializeSubagentForm({ ...form, description: 'Mine.' }))],
      reupload: [],
    });
    const { user } = open(route, withWaiting(over), null);
    expect((await screen.findByLabelText<HTMLTextAreaElement>('When to call it')).value).toBe(
      'Mine.',
    );
    await user.click(button('Drop them'));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    const instead = await screen.findByRole('button', { name: offer });
    expect(screen.getByText(e.other.waiting.lost)).toBeTruthy();
    expect(screen.queryByText(e.other.waiting.lostKept)).toBeNull();
    expect(sessionStorage.getItem(KEY)).toBeNull();
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
    await user.click(instead);
    await screen.findByLabelText('When to call it');
    expect(screen.queryByText(e.draftRestored)).toBeNull();
  });

  it('too large to compare takes nothing of what was typed', async () => {
    const { user, router } = open(EDIT, withWaiting(), null);
    await user.type(await screen.findByLabelText('When to call it'), ' Mine.');
    await user.click(button('Continue from it'));
    await user.click(await screen.findByRole('button', { name: 'Drop them' }));
    expect(await screen.findAllByText(e.other.waiting.lostKept)).not.toHaveLength(0);
    expect(whenToCall().value).toBe('Reviews code. Mine.');
    await waitFor(() => expect(whenToCall().readOnly).toBe(false));
    expect(router.state.location.search).toBe('');
  });
});

describe('SubagentEditorPage: the rejected version', () => {
  const REJECTED = `${EDIT}?from=rejected`;
  const MINE = serializeSubagentForm({ ...form, description: 'Rejected.' });
  const unpublished = { version: null, current: null, entry: null };
  const { files } = waiting;
  const withRejected = (over: Partial<ArtifactView> = {}) =>
    subagentView(1, CONTENT, {
      rejected: rejectedVersion({ name: SLUG, files }),
      ...over,
    });

  function open(route: string, shown: ArtifactView, diff: string | null = MINE) {
    signIn();
    const sent = setupEdit(shown, () => answer(waiting), folderView({ review: 'required' }));
    server.use(
      http.get(`${VIEW_URL}/diff`, ({ request }) =>
        new URL(request.url).search === `?from=0&to=rejected&id=${rejectedVersion().id}`
          ? HttpResponse.json(diffOf(diff))
          : errorResponse(422, 'invalid_request'),
      ),
    );
    return { sent, ...renderWithApp(routes, { route }) };
  }

  it('is told of on the page of the subagent', async () => {
    signIn();
    common();
    server.use(http.get(VIEW_URL, () => HttpResponse.json(withRejected(unpublished))));
    renderWithApp(routes, { route: `/subagents/${SLUG}` });
    expect(await screen.findByText('Maria rejected your version on Dec 3')).toBeTruthy();
    const link = await screen.findByRole('link', { name: 'Change it and send again' });
    expect(link.getAttribute('href')).toBe(REJECTED);
  });

  it('is told of with the note, and "Continue from it" sends its text', async () => {
    const { user, sent } = open(EDIT, withRejected());
    await screen.findByLabelText('When to call it');
    expect(screen.getByText('“Say which browsers we test.”')).toBeTruthy();
    await user.click(button('Continue from it'));
    await screen.findByText('You go on from the rejected version.');
    expect(whenToCall().value).toBe('Rejected.');
    expect(screen.queryByRole('button', { name: 'Continue from it' })).toBeNull();
    await user.click(button('Send for review'));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.fields).toEqual({ baseVersion: '1', keep: '[]' });
    expect(sent[0]!.files).toEqual({ [ENTRY]: MINE });
  });

  it.each([
    ['the published version', REJECTED, {}, 'Start from version 1 instead'],
    ['the template', EDIT, unpublished, 'Start from the template'],
  ])('too large to compare opens no empty editor: %s is offered', async (_, route, over, offer) => {
    const { user } = open(route, withRejected(over), null);
    expect(
      await screen.findByText('The text of your rejected version cannot be opened here'),
    ).toBeTruthy();
    await user.click(button(offer));
    await screen.findByLabelText('When to call it');
    // It was there: the person has chosen another text.
    expect(screen.queryByText(/There is no rejected version/)).toBeNull();
  });

  it('too large to compare takes nothing of what was typed', async () => {
    const { user } = open(EDIT, withRejected(), null);
    await user.type(await screen.findByLabelText('When to call it'), ' Mine.');
    await user.click(button('Continue from it'));
    await user.click(await screen.findByRole('button', { name: 'Drop them' }));
    expect(
      await screen.findAllByText(
        'The text of your rejected version is too large to open here. Your text is still here.',
      ),
    ).not.toHaveLength(0);
    expect(whenToCall().value).toBe('Reviews code. Mine.');
  });

  it.each([
    ['the address asks for it', REJECTED, {}, 'Start from version 1 instead', false],
    ['nothing is published', EDIT, unpublished, 'Start from the template', false],
    ['another one waits by now', EDIT, unpublished, 'Start from the template', true],
  ])('too large to compare, "Drop them" drops the draft: %s', async (...row) => {
    const [, route, over, offer, waits] = row;
    saveDraft(KEY, {
      user: 'u1',
      slug: SLUG,
      baseVersion: over === unpublished ? 0 : 1,
      message: '',
      files: [textFile(ENTRY, serializeSubagentForm({ ...form, description: 'Mine.' }))],
      reupload: [],
    });
    const { user } = open(route, withRejected(over), null);
    await screen.findByLabelText('When to call it');
    await user.click(button('Drop them'));
    const dialog = await screen.findByRole('alertdialog');
    if (waits) {
      const view = withRejected({ ...over, hasPending: true, pending: waiting });
      server.use(http.get(VIEW_URL, () => HttpResponse.json(view)));
    }
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    expect(await screen.findByRole('button', { name: offer })).toBeTruthy();
    expect(screen.getByText(e.other.rejected.lost)).toBeTruthy();
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('that is gone says so', async () => {
    open(REJECTED, subagentView());
    await screen.findByLabelText('When to call it');
    expect(screen.getByText(/^There is no rejected version to go on from now/)).toBeTruthy();
  });
});
