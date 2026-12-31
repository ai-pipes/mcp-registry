import type { ArtifactView, FileDiff, FolderView, VersionView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { draftKey, unfreezeDrafts } from '@/editor/draft.ts';
import { strings } from '@/strings.ts';
import { findEditor, typeInEditor } from '../../test/codemirror.ts';
import { artifactSummary, artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { readMultipart } from '../../test/multipart.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { serializeSubagentForm, type SubagentForm } from './subagentMd.ts';

const SLUG = 'reviewer';
const VIEW_URL = `/api/artifacts/subagent/${SLUG}`;
const EDIT = `/subagents/${SLUG}/edit`;
const t = strings.subagentEditor;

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
  reply: (sent: Sent, n: number) => Response = () => answer(version(2)),
) {
  const sent: Sent[] = [];
  common();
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

const save = () => screen.getByRole('button', { name: 'Save' });

/** `aria-checked` of the checkbox named `name`. */
const checked = (name: string) =>
  screen.getByRole('checkbox', { name }).getAttribute('aria-checked');

function replaceDoc(view: Awaited<ReturnType<typeof findEditor>>, text: string) {
  act(() => {
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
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
    await user.type(screen.getByLabelText('Description'), form.description);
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
    await user.type(screen.getByLabelText('Description'), form.description);
    await user.click(screen.getByRole('combobox', { name: 'Skills' }));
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
    const description = await screen.findByLabelText<HTMLTextAreaElement>('Description');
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

  it('Raw → Form with an unknown key stays on Raw and says why', async () => {
    signIn();
    setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await screen.findByLabelText('Description');
    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    const raw = await findEditor();
    expect(raw.state.doc.toString()).toBe(CONTENT);
    replaceDoc(raw, `---\nname: ${SLUG}\ndescription: d\ncolor: red\n---\n`);
    await user.click(screen.getByRole('tab', { name: 'Form' }));

    expect(await screen.findByText(t.cannotSwitch('unknown frontmatter key "color"'))).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Raw' }).getAttribute('aria-selected')).toBe('true');
    expect(screen.queryByLabelText('Description')).toBeNull();
  });

  it('Raw → Form reads comma-separated tools and skills; the raw text is saved as written', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await screen.findByLabelText('Description');
    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    const pasted = `---\nname: ${SLUG}\ndescription: d\ntools: Read, Grep, mcp__srv__do\nskills: code-review, deploy-docker\n---\nBe strict.\n`;
    replaceDoc(await findEditor(), pasted);
    await user.click(screen.getByRole('tab', { name: 'Form' }));

    expect(await screen.findByLabelText('Description')).toBeTruthy();
    expect(checked('Inherit all tools')).toBe('false');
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
    await screen.findByLabelText('Description');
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

  it('"Other tool" adds several tools separated by commas and refuses a repeated one', async () => {
    signIn();
    setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('checkbox', { name: 'Inherit all tools' }));
    const other = screen.getByLabelText('Other tool');
    await user.type(other, 'mcp__srv__a, mcp__srv__a');
    await user.click(screen.getByRole('button', { name: 'Add tool' }));
    expect(await screen.findByText(t.toolDuplicate)).toBeTruthy();
    await user.clear(other);
    await user.type(other, 'mcp__srv__a,,Read');
    await user.click(screen.getByRole('button', { name: 'Add tool' }));
    expect(await screen.findByText(t.toolInvalid)).toBeTruthy();
    await user.clear(other);
    await user.type(other, 'mcp__srv__a, Glob');
    await user.click(screen.getByRole('button', { name: 'Add tool' }));
    expect(screen.getByRole('button', { name: 'Remove mcp__srv__a' })).toBeTruthy();
    expect(screen.getByRole('checkbox', { name: 'Glob' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    expect(screen.queryByText(t.toolInvalid)).toBeNull();
  });

  it('"Other tool" refuses a lowercase name and accepts mcp__srv__do', async () => {
    signIn();
    const sent = setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.click(await screen.findByRole('checkbox', { name: 'Inherit all tools' }));
    const other = screen.getByLabelText('Other tool');
    await user.type(other, 'read');
    await user.click(screen.getByRole('button', { name: 'Add tool' }));
    expect(await screen.findByText(t.toolInvalid)).toBeTruthy();
    await user.clear(other);
    await user.type(other, 'mcp__srv__do');
    await user.click(screen.getByRole('button', { name: 'Add tool' }));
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
    setupEdit(subagentView(), () =>
      answer(version(null, { state: 'pending', baseVersion: 1, publishedAt: null })),
    );
    const { user, router } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Description'), '!');
    await user.click(save());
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

  it('a conflict says the subagent changed and offers a reload', async () => {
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
    await user.type(await screen.findByLabelText('Description'), ' Mine.');
    await user.click(save());

    const card = await screen.findByRole('alert');
    expect(within(card).getByText(t.conflict(2))).toBeTruthy();
    expect(within(card).getByRole('link', { name: 'What changed' }).getAttribute('href')).toBe(
      `/subagents/${SLUG}/diff?from=1&to=2`,
    );
    await user.click(within(card).getByRole('button', { name: t.reload }));
    await waitFor(() =>
      expect(screen.getByLabelText<HTMLTextAreaElement>('Description').value).toBe(
        'Changed elsewhere.',
      ),
    );
    expect(screen.queryByRole('alert')).toBeNull();
    expect(sessionStorage.getItem(draftKey('subagent', SLUG))).toBeNull();
    await user.type(screen.getByLabelText('Description'), '!');
    await user.click(save());
    await screen.findByText('Version 3 published');
    expect(sent[1]!.fields.baseVersion).toBe('2');
  });

  it('"Save over version N" sends the same text on top of N', async () => {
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
    );
    const { user } = renderWithApp(routes, { route: EDIT });
    await user.type(await screen.findByLabelText('Description'), ' Mine.');
    await user.click(save());
    const card = await screen.findByRole('alert');
    await user.click(within(card).getByRole('button', { name: 'Save over version 2' }));
    await screen.findByText('Version 3 published');
    expect(sent[1]!.fields).toEqual({ baseVersion: '2', keep: '[]' });
    expect(sent[1]!.files).toEqual(sent[0]!.files);
  });

  it('a never-published subagent starts from its pending diff with baseVersion 0', async () => {
    signIn();
    const diff: FileDiff[] = [
      {
        path: 'SUBAGENT.md',
        status: 'added',
        patch: `--- SUBAGENT.md\n+++ SUBAGENT.md\n@@ -0,0 +1,4 @@\n${CONTENT.split('\n')
          .slice(0, -1)
          .map((l) => `+${l}`)
          .join('\n')}\n`,
      },
    ];
    const pending = version(null, { state: 'pending', publishedAt: null });
    const sent = setupEdit(
      subagentView(1, CONTENT, { version: null, current: null, entry: null, pending }),
      () => answer(version(null, { state: 'pending', publishedAt: null })),
    );
    server.use(http.get(`${VIEW_URL}/diff`, () => HttpResponse.json(diff)));
    const { user } = renderWithApp(routes, { route: EDIT });
    const description = await screen.findByLabelText<HTMLTextAreaElement>('Description');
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
    await first.user.type(await screen.findByLabelText('Description'), ' Draft.');
    await waitFor(() => expect(sessionStorage.getItem(draftKey('subagent', SLUG))).not.toBeNull());
    first.unmount();

    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(strings.editor.draftRestored)).toBeTruthy();
    expect(screen.getByLabelText<HTMLTextAreaElement>('Description').value).toBe(
      'Reviews code. Draft.',
    );
  });

  it('counts the description in characters (code points), not UTF-16 units', async () => {
    signIn();
    setupEdit();
    const { user } = renderWithApp(routes, { route: EDIT });
    const description = await screen.findByLabelText<HTMLTextAreaElement>('Description');
    await user.clear(description);
    await user.click(description);
    await user.paste('😀'.repeat(1024)); // 2048 UTF-16 units
    expect(Array.from(description.value)).toHaveLength(1024);
    expect(screen.queryByText(t.descriptionTooLong(1024))).toBeNull();
    expect(save().hasAttribute('disabled')).toBe(false);
    await user.paste('😀');
    expect(await screen.findByText(t.descriptionTooLong(1024))).toBeTruthy();
    expect(save().hasAttribute('disabled')).toBe(true);
  });

  it('a member without canPublish sees "You cannot publish into this folder"', async () => {
    signIn();
    setupEdit();
    server.use(...artifactPageHandlers([folderView({ canPublish: false })]));
    renderWithApp(routes, { route: EDIT });
    expect(await screen.findByText(strings.editor.cannotPublish)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
  });
});
