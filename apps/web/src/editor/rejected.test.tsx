// The author of a rejected version sees why, and goes on from its text.
import type { ArtifactView, FileDiff, RejectedVersion } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { strings } from '@/strings.ts';
import { findEditor, typeInEditor } from '../../test/codemirror.ts';
import { artifactView, folderView, rejectedVersion, versionView } from '../../test/fixtures.ts';
import { readMultipart } from '../../test/multipart.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { draftKey, saveDraft, textFile, unfreezeDrafts, type Draft } from './draft.ts';

const SLUG = 'deploy-docker';
const VIEW_URL = `/api/artifacts/skill/${SLUG}`;
const EDIT = `/skills/${SLUG}/edit`;
const REJECTED = `${EDIT}?from=rejected`;
const KEY = draftKey('skill', SLUG);
const TITLE = 'Maria rejected your version on Dec 3';
const GO_ON = 'You go on from the rejected version.';
const BEGIN_PUBLISHED =
  'There is no rejected version to go on from now, so you begin with the published one.';
const BEGIN_TEMPLATE =
  'There is no rejected version to go on from now, so you begin with the template.';
const NONE = /There is no rejected version/;
const unpublished = { version: null, current: null, entry: null };

const file = (path: string, sha: string, binary = false) => ({
  path,
  size: 9,
  binary,
  sha256: sha.repeat(64),
});
const rejected = (over: Partial<RejectedVersion> = {}) =>
  rejectedVersion({ files: [file('SKILL.md', '1'), file('scripts/run.sh', 'a')], ...over });
const withRejected = (over: Partial<RejectedVersion> = {}, view: Partial<ArtifactView> = {}) =>
  artifactView({ rejected: rejected(over), ...view });

const added = (path: string, line: string | null): FileDiff => ({
  path,
  status: 'added',
  patch: line === null ? null : `--- ${path}\n+++ ${path}\n@@ -0,0 +1,1 @@\n+${line}\n`,
});
const DIFF = [added('SKILL.md', '# Rejected'), added('scripts/run.sh', null)];

/** Opens the page; `view` and `diff` are read at each request. What is sent is recorded. */
function open(
  route: string,
  view: ArtifactView | (() => ArtifactView),
  diff: (id: string | null) => Response | Promise<Response> = () => HttpResponse.json(DIFF),
) {
  const now = typeof view === 'function' ? view : () => view;
  const sent: Awaited<ReturnType<typeof readMultipart>>[] = [];
  const asked: string[] = [];
  server.use(
    ...artifactPageHandlers([folderView({ review: 'required' })]),
    http.get(VIEW_URL, () => HttpResponse.json(now())),
    http.get(`${VIEW_URL}/diff`, ({ request }) => {
      const { search, searchParams } = new URL(request.url);
      asked.push(search);
      return diff(searchParams.get('id'));
    }),
    http.put(VIEW_URL, async ({ request }) => {
      sent.push(await readMultipart(request));
      return HttpResponse.json({
        kind: 'skill',
        slug: SLUG,
        version: versionView({ number: null, state: 'pending' }),
      });
    }),
  );
  return { ...renderWithApp(routes, { route }), sent, asked };
}

const failed = () => errorResponse(500, 'internal');
const notFound = () => errorResponse(404, 'version_not_found', 'no such version');
const text = async () => (await findEditor()).state.doc.toString();
const button = (name: string) => screen.getByRole('button', { name });
const goOn = () => screen.queryByRole('button', { name: 'Continue from it' });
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
  signIn();
});

describe('the bar in the editor', () => {
  it('says why, over the published text, and offers the rejected one', async () => {
    const { user, router } = open(EDIT, withRejected());
    expect(await text()).toBe('# Deploy\n');
    expect(screen.getByText(TITLE).nextSibling?.textContent).toBe('“Say which browsers we test.”');
    await user.click(button('Continue from it'));
    expect(await screen.findByText(GO_ON)).toBeTruthy();
    expect(await text()).toBe('# Rejected\n');
    expect(router.state.location.search).toBe('?from=rejected');
    // Still told why, and it is that text already: one bar says both.
    expect(screen.getByText(TITLE).nextSibling?.textContent).toBe(
      `“Say which browsers we test.”${GO_ON}`,
    );
    expect(goOn()).toBeNull();
  });

  it('stands above the version that waits', async () => {
    open(
      EDIT,
      withRejected(
        {},
        {
          hasPending: true,
          pending: versionView({ number: null, state: 'pending', authorId: 'u7' }),
        },
      ),
    );
    const bar = await screen.findByText(TITLE);
    const waits = screen.getByText('Anna’s version from Dec 1 waits for review');
    expect(bar.compareDocumentPosition(waits)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  it('knows its text also when the edit began before it was rejected', async () => {
    saveDraft(KEY, draft({ from: { kind: 'waiting', versionId: rejected().id, baseVersion: 1 } }));
    open(EDIT, withRejected());
    expect(await screen.findByText(GO_ON)).toBeTruthy();
    expect(goOn()).toBeNull();
  });

  it('another version has been rejected since: the text is of an earlier one', async () => {
    saveDraft(KEY, draft({ from: { kind: 'rejected', versionId: 'gone', baseVersion: 1 } }));
    open(EDIT, withRejected());
    expect(
      await screen.findByText('You go on from a version that was rejected earlier.'),
    ).toBeTruthy();
    expect(goOn()).toBeTruthy();
  });
});

describe('going on from the rejected version', () => {
  it('asks for that very version, sends it over the published one, and the bar goes', async () => {
    let view = withRejected();
    const { user, router, sent, asked } = open(REJECTED, () => view);
    expect(await text()).toBe('# Rejected\n');
    expect(asked).toEqual([`?from=0&to=rejected&id=${rejected().id}`]);
    view = artifactView();
    await user.click(button('Send for review'));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/skills/${SLUG}`));
    expect(sent[0]!.fields).toEqual({ baseVersion: '1', keep: '["scripts/run.sh"]' });
    expect(sent[0]!.files).toEqual({ 'SKILL.md': '# Rejected\n' });
    await screen.findByRole('heading', { level: 1, name: SLUG });
    await waitFor(() => expect(screen.queryByText(TITLE)).toBeNull());
    // Its text is not asked for again.
    expect(asked).toHaveLength(1);
  });

  it('with nothing published it is what an edit begins with', async () => {
    const { user, sent } = open(EDIT, withRejected({ baseVersion: 0 }, unpublished), () =>
      HttpResponse.json([added('SKILL.md', '# Rejected'), added('scripts/run.sh', 'ls')]),
    );
    expect(await text()).toBe('# Rejected\n');
    expect(screen.queryByRole('button', { name: /^Start from version/ })).toBeNull();
    await user.click(button('Send for review'));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.fields).toEqual({ baseVersion: '0', keep: '[]' });
    expect(Object.keys(sent[0]!.files)).toEqual(['SKILL.md', 'scripts/run.sh']);
  });

  it('a draft wins over the address, and is given up only after a question', async () => {
    saveDraft(KEY, draft());
    const { user } = open(REJECTED, withRejected());
    expect(await text()).toBe('# Mine\n');
    await user.click(button('Continue from it'));
    const dialog = await screen.findByRole('alertdialog', { name: 'Drop your changes?' });
    expect(within(dialog).getByText(strings.editor.drop.again.rejected)).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(await text()).toBe('# Mine\n');
    await user.click(button('Continue from it'));
    await user.click(await screen.findByRole('button', { name: 'Drop them' }));
    expect(await screen.findByText(GO_ON)).toBeTruthy();
    expect(await text()).toBe('# Rejected\n');
    expect(sessionStorage.getItem(KEY)).toBeNull();
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
  });

  it('keeps the binary file that is the same and lists the one that differs', async () => {
    const { user, sent } = open(
      REJECTED,
      withRejected(
        {
          files: [
            file('SKILL.md', '1'),
            file('assets/same.png', 'c', true),
            file('assets/new.png', 'd', true),
          ],
        },
        {
          current: versionView({
            files: [
              file('SKILL.md', 'a'),
              file('assets/same.png', 'c', true),
              file('assets/new.png', 'e', true),
            ],
          }),
        },
      ),
    );
    await findEditor();
    expect(screen.getByText('Upload these files again').nextSibling?.textContent).toBe(
      `assets/new.png${strings.editor.reuploadMissing}`,
    );
    await user.click(button('Send for review'));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.fields['keep']).toBe('["assets/same.png"]');
  });

  it('made from an older version says what it replaces, with the comparison', async () => {
    open(REJECTED, withRejected({}, { version: 2, current: versionView({ number: 2 }) }));
    expect((await screen.findByText(/^You go on from the rejected version\./)).textContent).toBe(
      `${GO_ON} It was made from version 1, and version 2 is published now. What you send replaces it whole.`,
    );
    const link = screen.getByRole('link', { name: 'Compare versions 1 and 2' });
    expect(link.getAttribute('href')).toMatch(/from=1&to=2$/);
  });

  it('back to the published one', async () => {
    const { user, router } = open(REJECTED, withRejected());
    expect(await text()).toBe('# Rejected\n');
    await user.click(button('Start from version 1 instead'));
    // The button that takes its place would do the opposite: it does not get the focus.
    const back = await screen.findByRole('button', { name: 'Continue from it' });
    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement).not.toBe(back);
    expect(await text()).toBe('# Deploy\n');
    expect(router.state.location.search).toBe('');
  });
});

describe('a rejected version that is not there any more', () => {
  it.each([
    ['published', {}, REJECTED, '# Deploy\n', BEGIN_PUBLISHED],
    ['template', unpublished, EDIT, strings.editor.template(SLUG), BEGIN_TEMPLATE],
  ])('gone while it was read: the %s one opens, and it is said', async (...row) => {
    const [, over, route, opens, says] = row;
    let gone = false;
    const { asked } = open(
      route,
      () => (gone ? artifactView(over) : withRejected({}, over)),
      () => {
        gone = true;
        return notFound();
      },
    );
    expect(await text()).toBe(opens);
    expect(screen.getByText(says)).toBeTruthy();
    expect(screen.queryByText(TITLE)).toBeNull();
    expect(screen.queryByText(strings.editor.waits.maybe)).toBeTruthy();
    expect(asked).toHaveLength(1);
  });

  it('gone before the page was opened', async () => {
    const { asked } = open(REJECTED, artifactView());
    expect(await text()).toBe('# Deploy\n');
    expect(screen.getByText(BEGIN_PUBLISHED)).toBeTruthy();
    expect(asked).toEqual([]);
  });

  it('is asked for once, and is not denied while the artifact still names it', async () => {
    const { asked } = open(REJECTED, withRejected(), notFound);
    expect(await text()).toBe('# Deploy\n');
    expect(
      await screen.findAllByText('Your rejected version could not be loaded'),
    ).not.toHaveLength(0);
    expect(screen.getByText(TITLE)).toBeTruthy();
    expect(screen.queryByText(NONE)).toBeNull();
    expect(asked).toHaveLength(1);
  });

  it('nor is it denied to who would give up what was typed for it', async () => {
    const { user } = open(EDIT, withRejected(), notFound);
    typeInEditor(await findEditor(), 'mine\n');
    await user.click(button('Continue from it'));
    await user.click(await screen.findByRole('button', { name: 'Drop them' }));
    expect(await screen.findAllByText(strings.editor.other.rejected.notRead)).not.toHaveLength(0);
    expect(screen.queryByText(NONE)).toBeNull();
    expect(await text()).toBe('# Deploy\nmine\n');
  });

  it('a later one of the person has been rejected: that one is read', async () => {
    const later = '00000000-0000-4000-8000-0000000000f2';
    let id = rejected().id;
    open(
      REJECTED,
      () => withRejected({ id }),
      (of) => {
        if (of === later) return HttpResponse.json([added('SKILL.md', '# Later')]);
        id = later;
        return notFound();
      },
    );
    expect(await text()).toBe('# Later\n');
    expect(screen.getByText(GO_ON)).toBeTruthy();
    expect(screen.queryByText(BEGIN_PUBLISHED)).toBeNull();
  });

  it.each([
    ['"Continue from it"', EDIT, 'Continue from it', {}],
    ['"Drop them"', REJECTED, 'Drop them', {}],
    ['"Drop them", nothing published', EDIT, 'Drop them', unpublished],
  ])('takes nothing of what was typed: %s', async (_, route, press, over) => {
    saveDraft(KEY, draft({ baseVersion: over === unpublished ? 0 : 1 }));
    let gone = false;
    const { user } = open(
      route,
      () => (gone ? artifactView(over) : withRejected({}, over)),
      () => {
        gone = true;
        return notFound();
      },
    );
    expect(await text()).toBe('# Mine\n');
    await user.click(button(press));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    expect(
      await screen.findAllByText(
        'There is no rejected version to go on from now. Your text is still here.',
      ),
    ).not.toHaveLength(0);
    expect(await text()).toBe('# Mine\n');
    await waitFor(async () => expect((await findEditor()).state.readOnly).toBe(false));
    expect(sessionStorage.getItem(KEY)).not.toBeNull();
  });
});

const refresh = (app: ReturnType<typeof open>) =>
  act(() => app.queryClient.invalidateQueries({ queryKey: artifactKeys.view('skill', SLUG) }));

/** Opens the editor with an earlier answer about the skill in the cache. */
async function openCached(route: string, before: ArtifactView, ...rest: [() => ArtifactView]) {
  const app = open('/skills/new', ...rest);
  await screen.findByLabelText('Name');
  app.queryClient.setQueryData(artifactKeys.view('skill', SLUG), before);
  await act(() => app.router.navigate(route));
  return app;
}

describe('that there is no rejected version', () => {
  const others = versionView({
    id: '00000000-0000-4000-8000-0000000000e1',
    number: null,
    state: 'pending',
    authorId: 'u7',
    files: [file('SKILL.md', '2')],
  });

  it('is not said when that could not be checked, until it is', async () => {
    const app = await openCached(REJECTED, artifactView(), () => artifactView());
    server.use(http.get(VIEW_URL, failed));
    await refresh(app);
    await screen.findByText(
      'It could not be checked whether your rejected version is still there, so you begin with the published one.',
    );
    expect(screen.queryByText(NONE)).toBeNull();
    server.use(http.get(VIEW_URL, () => HttpResponse.json(artifactView())));
    await refresh(app);
    expect(await screen.findByText(BEGIN_PUBLISHED)).toBeTruthy();
  });

  it('is not said from the start when the refresh of an earlier answer fails', async () => {
    let fail = false;
    const app = open('/skills/new', artifactView());
    server.use(
      http.get(VIEW_URL, () => {
        fail = true;
        return failed();
      }),
    );
    await screen.findByLabelText('Name');
    app.queryClient.setQueryData(artifactKeys.view('skill', SLUG), artifactView());
    await act(() => app.router.navigate(REJECTED));
    expect(await text()).toBe('# Deploy\n');
    expect(fail).toBe(true);
    expect(screen.getByText(/^It could not be checked/)).toBeTruthy();
    expect(screen.queryByText(NONE)).toBeNull();
  });

  it('is said no more once there is one', async () => {
    let view = artifactView();
    const app = open(REJECTED, () => view);
    expect(await screen.findByText(BEGIN_PUBLISHED)).toBeTruthy();
    view = withRejected();
    await refresh(app);
    expect(await screen.findByText(TITLE)).toBeTruthy();
    expect(screen.queryByText(NONE)).toBeNull();
  });

  it('is not said to who did not ask for it: another version waits by now', async () => {
    const waits = withRejected({}, { ...unpublished, hasPending: true, pending: others });
    await openCached(EDIT, withRejected({}, unpublished), () => waits);
    expect(await text()).toBe('# Rejected\n');
    expect(screen.getByText('You go on from the waiting version.')).toBeTruthy();
    expect(screen.getByText(TITLE)).toBeTruthy();
    expect(screen.queryAllByText(strings.editor.other.rejected.failed)).toHaveLength(0);
    expect(screen.queryByText(NONE)).toBeNull();
  });

  it('nor that it could not be loaded, when another version waits before its text has come', async () => {
    let view = withRejected({}, unpublished);
    const app = open(
      EDIT,
      () => view,
      (id) => (id === null ? HttpResponse.json(DIFF) : new Promise<never>(() => {})),
    );
    await waitFor(() => expect(app.asked).toHaveLength(1));
    view = { ...view, hasPending: true, pending: others };
    await act(() =>
      app.queryClient.invalidateQueries({
        queryKey: artifactKeys.view('skill', SLUG),
        exact: true,
      }),
    );
    expect(await text()).toBe('# Rejected\n');
    expect(screen.getByText('You go on from the waiting version.')).toBeTruthy();
    expect(screen.getByText(TITLE)).toBeTruthy();
    expect(screen.queryAllByText(strings.editor.other.rejected.failed)).toHaveLength(0);
    expect(screen.queryByText(NONE)).toBeNull();
  });

  it('"Drop them" goes on from it as promised, though another version waits by now', async () => {
    saveDraft(KEY, draft({ baseVersion: 0 }));
    let view = withRejected({}, unpublished);
    const { user, asked } = open(EDIT, () => view);
    expect(await text()).toBe('# Mine\n');
    await user.click(button('Drop them'));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText(strings.editor.drop.again.rejected)).toBeTruthy();
    view = { ...view, hasPending: true, pending: others };
    await user.click(within(dialog).getByRole('button', { name: 'Drop them' }));
    expect(await screen.findByText(GO_ON)).toBeTruthy();
    expect(asked).toEqual([`?from=0&to=rejected&id=${rejected().id}`]);
    expect(screen.queryByText(NONE)).toBeNull();
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });
});

describe('a rejected version that could not be read', () => {
  it('says so, can be tried again, and is not said to be gone', async () => {
    let diff = failed;
    const { user } = open(REJECTED, withRejected(), () => diff());
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Your rejected version could not be loaded');
    expect(screen.queryByText(BEGIN_PUBLISHED)).toBeNull();
    diff = () => HttpResponse.json(DIFF);
    await user.click(within(alert).getByRole('button'));
    expect(await text()).toBe('# Rejected\n');
  });

  it('offers the published one', async () => {
    const { user, router } = open(REJECTED, withRejected(), failed);
    await user.click(await screen.findByRole('button', { name: 'Start from version 1 instead' }));
    expect(await text()).toBe('# Deploy\n');
    expect(router.state.location.search).toBe('');
    expect(screen.queryByText(BEGIN_PUBLISHED)).toBeNull();
  });

  it('takes nothing of what was typed, and can be asked for again', async () => {
    let diff = failed;
    const { user } = open(EDIT, withRejected(), () => diff());
    typeInEditor(await findEditor(), 'mine\n');
    await user.click(button('Continue from it'));
    await user.click(await screen.findByRole('button', { name: 'Drop them' }));
    expect(
      await screen.findAllByText(
        'Your rejected version could not be loaded. Your text is still here.',
      ),
    ).not.toHaveLength(0);
    expect(await text()).toBe('# Deploy\nmine\n');
    diff = () => HttpResponse.json(DIFF);
    await user.click(button('Continue from it'));
    await user.click(await screen.findByRole('button', { name: 'Drop them' }));
    expect(await screen.findByText(GO_ON)).toBeTruthy();
  });
});
