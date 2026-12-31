// Pages with typed text read their data again in the background (a new focus of the window, the
// menu): a failure of that must not cost the person what they typed.
import type { ArtifactKind } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { strings } from '@/strings.ts';
import { findEditor, typeInEditor } from '../../test/codemirror.ts';
import { artifactView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { draftKey, saveDraft, textFile, unfreezeDrafts } from './draft.ts';

const SLUG = 'deploy-docker';
const SUBAGENT = '---\nname: deploy-docker\ndescription: Deploys.\n---\n# Deploy\n';
const TYPED = 'typed text';

const viewUrl = (kind: ArtifactKind) => `/api/artifacts/${kind}/${SLUG}`;
const viewOf = (kind: ArtifactKind) =>
  kind === 'skill'
    ? artifactView()
    : artifactView({
        kind,
        entry: { path: 'SUBAGENT.md', content: SUBAGENT, sha256: 'a'.repeat(64) },
      });

const broken = () => errorResponse(500, 'internal');
const refused = () => errorResponse(403, 'forbidden');
const missing = () => errorResponse(404, 'not_found');

const newSkill = { page: 'a new skill', kind: 'skill', route: '/skills/new' } as const;
const newSubagent = { page: 'a new subagent', kind: 'subagent', route: '/subagents/new' } as const;
const skill = { page: 'a skill', kind: 'skill', route: `/skills/${SLUG}/edit` } as const;
const subagent = {
  page: 'a subagent',
  kind: 'subagent',
  route: `/subagents/${SLUG}/edit`,
} as const;
type Page = typeof newSkill | typeof newSubagent | typeof skill | typeof subagent;

const folders = { what: 'the folders', url: '/api/folders', key: artifactKeys.folders };
const artifact = ({ kind }: Page) => ({
  what: 'the artifact',
  url: viewUrl(kind),
  key: artifactKeys.view(kind, SLUG),
});

const pending = (n: number) =>
  versionView({
    id: `00000000-0000-4000-8000-00000000040${n}`,
    number: null,
    state: 'pending',
    publishedAt: null,
    files: ['SKILL.md', 'SUBAGENT.md'].map((path) => ({
      path,
      size: 6,
      binary: false,
      sha256: String(n).repeat(64),
    })),
  });

/** Opens the page and types; `again` asks a request again. */
async function openAndType(page: Page) {
  signIn();
  server.use(
    ...artifactPageHandlers(),
    http.get(viewUrl(page.kind), () => HttpResponse.json(viewOf(page.kind))),
    http.get('/api/artifacts/skill', () => HttpResponse.json({ artifacts: [] })),
  );
  const app = renderWithApp(routes, { route: page.route });
  typeInEditor(await findEditor(), TYPED);
  const again = (key: readonly unknown[]) =>
    act(async () => {
      await app.queryClient.invalidateQueries({ queryKey: key });
      // The page hears of the answer in a later task: it must have drawn it before anything is checked.
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  return { ...app, again };
}

const text = async () => (await findEditor()).state.doc.toString();

/** Follows Cancel: the page asks first. */
async function leavingAsks(user: Awaited<ReturnType<typeof openAndType>>['user']) {
  await user.click(screen.getByRole('link', { name: 'Cancel' }));
  const dialog = await screen.findByRole('alertdialog');
  expect(within(dialog).getByText(strings.editor.leaveUnsent.title)).toBeTruthy();
}

beforeEach(() => {
  sessionStorage.clear();
  unfreezeDrafts();
});

describe('a failed refetch under an editor', () => {
  it.each([
    { ...newSkill, ...folders },
    { ...newSubagent, ...folders },
    { ...skill, ...folders },
    { ...subagent, ...folders },
    { ...skill, ...artifact(skill) },
    { ...subagent, ...artifact(subagent) },
  ])('of $what keeps the text of $page, and leaving asks', async (page) => {
    const { user, queryClient, again } = await openAndType(page);
    const editor = await findEditor();
    const typed = await text();
    expect(typed).toContain(TYPED);

    server.use(http.get(page.url, broken));
    await again(page.key);
    expect(
      queryClient.getQueryCache().find({ queryKey: page.key, exact: false })?.state.status,
    ).toBe('error');
    expect(screen.queryByRole('alert')).toBeNull();

    server.use(
      ...artifactPageHandlers(),
      http.get(viewUrl(page.kind), () => HttpResponse.json(viewOf(page.kind))),
    );
    await again(page.key);
    // The same editor, not one opened again: its undo history and cursor are there too.
    expect(await findEditor()).toBe(editor);
    expect(await text()).toBe(typed);
    await leavingAsks(user);
  });

  it.each([
    { ...newSkill, ...folders, answer: refused },
    { ...newSubagent, ...folders, answer: refused },
    { ...skill, ...folders, answer: refused },
    { ...subagent, ...folders, answer: refused },
    { ...skill, ...artifact(skill), answer: missing },
    { ...subagent, ...artifact(subagent), answer: missing },
  ])(
    'that refuses $what closes $page and gives the text back when it opens again',
    async (page) => {
      const { user, again } = await openAndType(page);
      const typed = await text();
      server.use(http.get(page.url, page.answer));
      await again(page.key);
      await waitFor(() => expect(screen.queryByTestId('code-editor')).toBeNull());

      server.use(
        ...artifactPageHandlers(),
        http.get(viewUrl(page.kind), () => HttpResponse.json(viewOf(page.kind))),
      );
      await again(page.key);
      expect(await text()).toBe(typed);
      expect(screen.getByText(strings.editor.draftRestored)).toBeTruthy();
      await leavingAsks(user);
    },
  );

  it.each([
    [skill, 'SKILL.md'],
    [subagent, 'SUBAGENT.md'],
  ] as const)(
    'keeps the text when a new pending version of $page cannot be read',
    async (page, entry) => {
      signIn();
      let current = pending(1);
      server.use(
        ...artifactPageHandlers(),
        http.get(viewUrl(page.kind), () =>
          HttpResponse.json(
            artifactView({
              kind: page.kind,
              version: null,
              current: null,
              entry: null,
              hasPending: true,
              pending: current,
            }),
          ),
        ),
        http.get(`${viewUrl(page.kind)}/diff`, () =>
          HttpResponse.json([
            {
              path: entry,
              status: 'added',
              patch: `--- ${entry}\n+++ ${entry}\n@@ -0,0 +1,1 @@\n+# One\n`,
            },
          ]),
        ),
        http.get('/api/artifacts/skill', () => HttpResponse.json({ artifacts: [] })),
      );
      const { queryClient, user } = renderWithApp(routes, { route: page.route });
      typeInEditor(await findEditor(), TYPED);
      const editor = await findEditor();

      current = pending(2);
      server.use(http.get(`${viewUrl(page.kind)}/diff`, broken));
      await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.all }));
      await waitFor(() => expect(queryClient.isFetching()).toBe(0));
      expect(await findEditor()).toBe(editor);
      expect(await text()).toBe(`# One\n${TYPED}`);
      await leavingAsks(user);
    },
  );

  it('keeps a restored draft when a version is published meanwhile and its base cannot be read', async () => {
    saveDraft(draftKey('skill', SLUG), {
      user: 'u1',
      slug: SLUG,
      baseVersion: 1,
      message: '',
      files: [textFile('SKILL.md', '# Mine\n')],
      reupload: [],
    });
    const { queryClient, user } = await openAndType(skill);
    const editor = await findEditor();
    server.use(
      http.get(viewUrl('skill'), () =>
        HttpResponse.json(artifactView({ version: 2, current: versionView({ number: 2 }) })),
      ),
      http.get(`${viewUrl('skill')}/versions/1`, broken),
    );
    await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.all }));
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(await findEditor()).toBe(editor);
    expect(await text()).toBe(`# Mine\n${TYPED}`);
    await leavingAsks(user);
  });

  it('a conflict whose latest version cannot be read says so, not the version it knew', async () => {
    const { user } = await openAndType(skill);
    server.use(
      http.put(viewUrl('skill'), () => errorResponse(409, 'version_conflict', 'conflict')),
      http.get(viewUrl('skill'), broken),
    );
    await user.click(screen.getByRole('button', { name: 'Publish' }));
    expect((await screen.findByRole('alert')).textContent).toContain(strings.errors.http(500));
    expect(screen.queryByText(strings.editor.conflict(1))).toBeNull();
    expect(await text()).toContain(TYPED);
  });
});
