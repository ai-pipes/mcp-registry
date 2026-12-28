import {
  CheckBaselineRequest,
  SetBaselineRequest,
  type ArtifactSummary,
  type Baseline,
} from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { artifactSummary, baseline, folderView } from '../../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';

const PERSON = '99999999-9999-4999-8999-999999999999';

const deploy = baseline();
const review = baseline({
  skill: 'code-review',
  folder: 'ops',
  access: { kind: 'groups', groups: ['dev', 'qa'], users: [PERSON] },
  mode: 'required',
});
const skill = (slug: string, overrides: Partial<ArtifactSummary> = {}) =>
  artifactSummary({ slug, name: slug, ...overrides });

/** The server: it keeps what is given out. `put` answers a save in its place. */
function setup(
  given: Baseline[] = [review, deploy],
  {
    active = [skill('deploy-docker'), skill('code-review'), skill('sql-style')],
    put,
  }: { active?: ArtifactSummary[]; put?: () => Response | Promise<Response> } = {},
) {
  const world = { given, active };
  const calls = {
    lists: 0,
    checks: [] as unknown[],
    puts: [] as { slug: string; body: unknown }[],
    stopped: [] as string[],
  };
  signIn('admin');
  server.use(
    foldersHandler([
      folderView({ slug: 'general', name: 'General stuff' }),
      folderView({ slug: 'ops', name: 'Ops' }),
    ]),
    http.get('/api/baselines', () => {
      calls.lists += 1;
      return HttpResponse.json(world.given);
    }),
    // One skill a page: the page must follow the cursor to know them all.
    http.get('/api/artifacts/skill', ({ request }) => {
      const at = Number(new URL(request.url).searchParams.get('cursor') ?? 0);
      return HttpResponse.json({
        artifacts: world.active.slice(at, at + 1),
        ...(at + 1 < world.active.length && { nextCursor: String(at + 1) }),
      });
    }),
    http.get('/api/groups/known', () => HttpResponse.json(['dev', 'ops'])),
    http.put('/api/baselines/:slug', async ({ request, params }) => {
      const slug = String(params['slug']);
      const body = SetBaselineRequest.parse(await request.json());
      calls.puts.push({ slug, body });
      if (put) return put();
      world.given = [
        ...world.given.filter((b) => b.skill !== slug),
        { skill: slug, folder: 'general', ...body },
      ];
      return new HttpResponse(null, { status: 204 });
    }),
    http.post('/api/baselines/:slug/check', async ({ request }) => {
      const { access } = CheckBaselineRequest.parse(await request.json());
      calls.checks.push(access);
      const groups = access.kind === 'groups' ? access.groups : [];
      return HttpResponse.json({
        folder: { slug: 'general', name: 'General stuff' },
        unreached: {
          everyone: access.kind === 'all',
          groups: groups.filter((g) => g === 'qa'),
          people: [],
        },
      });
    }),
    http.delete('/api/baselines/:slug', ({ params }) => {
      const slug = String(params['slug']);
      calls.stopped.push(slug);
      world.given = world.given.filter((b) => b.skill !== slug);
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { world, calls };
}

const open = (search = '', options = {}) =>
  renderWithApp(routes, { route: `/admin/baselines${search}`, ...options });
type User = ReturnType<typeof open>['user'];

const row = async (name: string) =>
  within((await screen.findByRole('link', { name })).closest('tr')!);
const results = () => screen.getByRole('region', { name: 'Results' });
const shown = () =>
  within(results())
    .queryAllByRole('link')
    .map((a) => a.textContent);
const sheet = async (name = 'Give out a skill') =>
  within(await screen.findByRole('dialog', { name }));
type Sheet = Awaited<ReturnType<typeof sheet>>;

function deferred() {
  let resolve!: (answer: Response) => void;
  const promise = new Promise<Response>((settle) => {
    resolve = settle;
  });
  return { promise, resolve };
}

async function refreshed(queryClient: ReturnType<typeof open>['queryClient']) {
  await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.baselines }));
}

async function giveOut(user: User) {
  // The button moves when nothing is given out.
  await waitFor(() => expect(within(results()).queryByText('Loading…')).toBeNull());
  await user.click(await screen.findByRole('button', { name: 'Give out a skill' }));
  return sheet();
}
async function change(user: User, slug: string) {
  await user.click(await screen.findByRole('button', { name: `Change who gets ${slug}` }));
  return sheet(`Who gets ${slug}`);
}
async function pick(user: User, dialog: Sheet, slug: string) {
  const field = dialog.getByRole('combobox', { name: 'Skill' });
  await user.clear(field);
  await user.type(field, slug);
  await user.click(await screen.findByRole('option', { name: new RegExp(`^${slug}`) }));
}
const checked = (dialog: Sheet) =>
  dialog
    .getAllByRole('radio')
    .filter((r) => r.getAttribute('aria-checked') === 'true')
    .map((r) => r.closest('label')?.textContent);
const START = ['Groups and people only', 'Yes, for themselves'];
const ALREADY = 'This skill is given out already. You are changing who gets it.';

async function choose(user: User, filter: string, option: string) {
  await user.click(await screen.findByRole('combobox', { name: filter }));
  await user.click(await screen.findByRole('option', { name: option }));
}

describe('the list', () => {
  it('names the skill, its folder, the groups, and whether people may remove it', async () => {
    setup();
    open();
    const its = await row('code-review');
    expect(its.getByRole('link').getAttribute('href')).toBe('/skills/code-review');
    expect(its.getByText('Ops')).toBeTruthy();
    expect(its.getByText('dev, qa, 1 person')).toBeTruthy();
    expect(its.getByText('Cannot remove it')).toBeTruthy();
    const other = await row('deploy-docker');
    expect(other.getByText('General stuff')).toBeTruthy();
    expect(other.getByText('Everyone')).toBeTruthy();
    expect(other.getByText('May remove it')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1, name: 'Team skills' })).toBeTruthy();
    expect(screen.getByText('2 skills')).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/baseline/i);
  });

  it('says that an archived skill and one that is not published reach nobody', async () => {
    setup([deploy, review, baseline({ skill: 'gone' })], {
      active: [skill('deploy-docker'), skill('code-review', { version: null })],
    });
    open();
    const archived = await row('gone');
    expect(archived.getByText('Nobody now')).toBeTruthy();
    expect(archived.getByText('The skill is archived. It was for everyone.')).toBeTruthy();
    const waits = await row('code-review');
    expect(waits.getByText('Nobody yet')).toBeTruthy();
    expect(waits.getByText('It is not published yet. It is for dev, qa, 1 person.')).toBeTruthy();
    expect((await row('deploy-docker')).queryByText(/^Nobody/)).toBeNull();
  });

  it('does not say so without the active skills, nor from an earlier answer', async () => {
    const { world } = setup([baseline({ skill: 'gone' })]);
    let broken = true;
    server.use(
      http.get('/api/artifacts/skill', () =>
        broken
          ? errorResponse(500, 'internal')
          : HttpResponse.json({ artifacts: [...world.active] }),
      ),
    );
    const { user, queryClient } = open();
    const title = 'Which of these skills are archived or not published could not be checked';
    expect(await screen.findByText(title)).toBeTruthy();
    expect((await row('gone')).getByText('Everyone')).toBeTruthy();
    expect(screen.queryByText('Nobody now')).toBeNull();
    broken = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Nobody now')).toBeTruthy();
    expect(screen.queryByText(title)).toBeNull();
    broken = true;
    await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.all }));
    expect(await screen.findByText(title)).toBeTruthy();
    expect(screen.queryByText('Nobody now')).toBeNull();
  });

  it('reads the active skills again before it calls a skill archived that others have just given out', async () => {
    const { world } = setup([deploy]);
    const { queryClient } = open();
    await row('deploy-docker');
    const later = deferred();
    let reads = 0;
    server.use(
      http.get('/api/artifacts/skill', () => {
        reads += 1;
        return later.promise;
      }),
    );
    // Created and given out elsewhere; and one that is archived.
    world.given = [deploy, baseline({ skill: 'fresh' }), baseline({ skill: 'gone' })];
    await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.baselines }));
    expect((await row('fresh')).getByText('Everyone')).toBeTruthy();
    await waitFor(() => expect(reads).toBe(1));
    expect(screen.queryByText('Nobody now')).toBeNull();
    later.resolve(HttpResponse.json({ artifacts: [skill('deploy-docker'), skill('fresh')] }));
    expect(await (await row('gone')).findByText('Nobody now')).toBeTruthy();
    expect((await row('fresh')).queryByText('Nobody now')).toBeNull();
    // Missing still, from an answer that is not older: not asked again.
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(reads).toBe(1);
  });

  it('goes on calling a skill archived while a refresh reads the active skills again', async () => {
    const { world } = setup([deploy, baseline({ skill: 'gone' })]);
    const { queryClient } = open();
    expect(await (await row('gone')).findByText('Nobody now')).toBeTruthy();
    const later = deferred();
    let reads = 0;
    server.use(
      http.get('/api/artifacts/skill', () => {
        reads += 1;
        return later.promise;
      }),
    );
    world.given = [...world.given, baseline({ skill: 'fresh' })];
    await refreshed(queryClient);
    await waitFor(() => expect(reads).toBe(1));
    expect((await row('gone')).getByText('Nobody now')).toBeTruthy();
    // Of this one no answer has said so yet.
    expect((await row('fresh')).queryByText('Nobody now')).toBeNull();
    later.resolve(HttpResponse.json({ artifacts: [skill('deploy-docker'), skill('gone')] }));
    expect(await (await row('fresh')).findByText('Nobody now')).toBeTruthy();
    expect((await row('gone')).queryByText('Nobody now')).toBeNull();
  });

  it('asks once when that reading fails', async () => {
    const { world } = setup([deploy]);
    const { queryClient } = open();
    await row('deploy-docker');
    let reads = 0;
    server.use(
      http.get('/api/artifacts/skill', () => {
        reads += 1;
        return errorResponse(500, 'internal');
      }),
    );
    world.given = [baseline({ skill: 'gone' })];
    await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.baselines }));
    expect(await screen.findByText(/could not be checked/)).toBeTruthy();
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(reads).toBe(1);
    expect(screen.queryByText('Nobody now')).toBeNull();
  });

  it('keeps the search and the filters in the address', async () => {
    setup([
      deploy,
      review,
      baseline({ skill: 'sql-style', access: { kind: 'groups', groups: ['everyone'] } }),
    ]);
    const { user, router } = open('?who=g:everyone');
    await row('sql-style');
    expect(shown()).toEqual(['sql-style']);
    await choose(user, 'Who gets it', 'Everyone');
    expect(shown()).toEqual(['deploy-docker']);
    expect(router.state.location.search).toBe('?who=everyone');
    await choose(user, 'Who gets it', 'Given to anyone');
    await choose(user, 'Folder', 'Ops');
    expect(shown()).toEqual(['code-review']);
    await choose(user, 'Folder', 'All folders');
    await choose(user, 'Can they remove it?', 'May remove it');
    expect(shown()).toEqual(['deploy-docker', 'sql-style']);
    await user.type(screen.getByRole('searchbox', { name: 'Find a skill' }), 'SQL');
    expect(shown()).toEqual(['sql-style']);
    expect(router.state.location.search).toBe('?remove=may&q=SQL');
    await choose(user, 'Can they remove it?', 'Cannot remove it');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(shown()).toHaveLength(3);
    expect(document.activeElement).toBe(results());
  });

  it('shows 20 skills at a time', async () => {
    setup(Array.from({ length: 21 }, (_, i) => baseline({ skill: `s-${i}` })));
    const { user } = open();
    await row('s-0');
    expect(shown()).toHaveLength(20);
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(shown()).toEqual(['s-20']);
  });

  it('shows the hidden characters of a group and a folder', async () => {
    setup([baseline({ access: { kind: 'groups', groups: ['g\u200bp'] } })]);
    server.use(foldersHandler([folderView({ slug: 'general', name: 'Ge\u200bneral' })]));
    open();
    const its = await row('deploy-docker');
    expect(its.getByText('U+200B', { selector: 'td:nth-child(2) mark' })).toBeTruthy();
    expect(its.getByText('U+200B', { selector: 'td:nth-child(3) mark' })).toBeTruthy();
  });

  it('is empty: says so and offers to give out a skill, once', async () => {
    setup([]);
    const { user } = open();
    expect(await screen.findByText('No skill is given out yet')).toBeTruthy();
    expect(screen.queryByRole('searchbox')).toBeNull();
    // One button: `giveOut` fails for two.
    await giveOut(user);
  });

  it('a refusal of the list shows the server text; a failed refresh keeps the list', async () => {
    setup();
    let failure: [number, string, string] | undefined = [403, 'forbidden', 'admins only'];
    server.use(http.get('/api/baselines', () => (failure ? errorResponse(...failure) : undefined)));
    const { user, queryClient } = open();
    expect(await screen.findByText('admins only')).toBeTruthy();
    expect(screen.queryByText('No skill is given out yet')).toBeNull();
    failure = undefined;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await row('code-review');
    failure = [500, 'internal', 'internal'];
    await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.baselines }));
    expect(await screen.findByText('This list may be out of date')).toBeTruthy();
    expect(shown()).toEqual(['code-review', 'deploy-docker']);
    await user.type(screen.getByRole('searchbox'), 'zzz');
    expect(screen.queryByText('Nothing found')).toBeNull();
    expect(screen.getAllByText('Nothing found in the earlier list')).toHaveLength(2);
  });

  it('a member sees Access denied, and the list is not asked for', async () => {
    const { calls } = setup();
    signIn('member');
    open();
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(calls.lists).toBe(0);
  });
});

describe('Stop giving', () => {
  it('asks first, and hands the focus to the list', async () => {
    const { calls } = setup();
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Stop giving deploy-docker' }));
    const question = within(
      await screen.findByRole('alertdialog', { name: 'Stop giving deploy-docker?' }),
    );
    expect(
      question.getByText(
        'It stays in Library. People who did not add it themselves and do not follow its folder stop getting it.',
      ),
    ).toBeTruthy();
    expect(calls.stopped).toEqual([]);
    await user.click(question.getByRole('button', { name: 'Stop giving' }));
    expect(await screen.findByText('No longer given out')).toBeTruthy();
    expect(calls.stopped).toEqual(['deploy-docker']);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(shown()).toEqual(['code-review']);
    await waitFor(() => expect(document.activeElement).toBe(results()));
  });

  it('shows a refusal in the question', async () => {
    setup();
    server.use(
      http.delete('/api/baselines/:slug', () => errorResponse(403, 'forbidden', 'not now')),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Stop giving deploy-docker' }));
    const question = within(await screen.findByRole('alertdialog'));
    await user.click(question.getByRole('button', { name: 'Stop giving' }));
    expect(await question.findByText('not now')).toBeTruthy();
  });
});

describe('Give out a skill', () => {
  it('starts with groups and people who may remove it', async () => {
    const { calls } = setup();
    const { user } = open();
    const dialog = await giveOut(user);
    expect(checked(dialog)).toEqual(START);
    await pick(user, dialog, 'sql-style');
    expect(dialog.queryByText(ALREADY)).toBeNull();
    expect(calls.checks).toEqual([]);
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'dev{Enter}');
    await user.click(dialog.getByText('No, it is required'));
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    expect(await screen.findByText('Saved')).toBeTruthy();
    expect(calls.puts).toEqual([
      {
        slug: 'sql-style',
        body: { access: { kind: 'groups', groups: ['dev'] }, mode: 'required' },
      },
    ]);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect((await row('sql-style')).getByText('Cannot remove it')).toBeTruthy();
  });

  it('a skill that is given out already comes with its settings, another one without them', async () => {
    const { calls } = setup();
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'code-review');
    expect(await dialog.findByText(ALREADY)).toBeTruthy();
    expect(checked(dialog)).toEqual(['Groups and people only', 'No, it is required']);
    expect(dialog.getByRole('button', { name: 'Remove group qa' })).toBeTruthy();
    expect(dialog.getByRole('button', { name: 'Save' })).toBeTruthy();
    await pick(user, dialog, 'deploy-docker');
    expect(checked(dialog)).toEqual(['Everyone', 'Yes, for themselves']);
    await pick(user, dialog, 'sql-style');
    expect(dialog.queryByText(ALREADY)).toBeNull();
    expect(checked(dialog)).toEqual(START);
    expect(dialog.queryByRole('button', { name: /^Remove group/ })).toBeNull();
    await pick(user, dialog, 'code-review');
    await user.click(dialog.getByRole('button', { name: 'Remove group qa' }));
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(calls.puts).toHaveLength(1));
    expect(calls.puts[0]).toEqual({
      slug: 'code-review',
      body: { access: { kind: 'groups', groups: ['dev'], users: [PERSON] }, mode: 'required' },
    });
  });

  it('keeps what was entered before the skill, also after it was asked for', async () => {
    const { calls } = setup();
    const { user } = open();
    const dialog = await giveOut(user);
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'dev{Enter}');
    await user.click(dialog.getByText('No, it is required'));
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    await dialog.findByText('Choose a skill');
    await pick(user, dialog, 'sql-style');
    expect(dialog.queryByText('Choose a skill', { selector: 'p' })).toBeNull();
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    await waitFor(() => expect(calls.puts).toHaveLength(1));
    expect(calls.puts[0]).toEqual({
      slug: 'sql-style',
      body: { access: { kind: 'groups', groups: ['dev'] }, mode: 'required' },
    });
  });

  it('shows the settings of a skill that is given out, whatever was entered before', async () => {
    setup();
    const { user } = open();
    const dialog = await giveOut(user);
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'mine{Enter}');
    await pick(user, dialog, 'code-review');
    expect(await dialog.findByText(ALREADY)).toBeTruthy();
    expect(dialog.queryByRole('button', { name: 'Remove group mine' })).toBeNull();
    expect(dialog.getByRole('button', { name: 'Remove group qa' })).toBeTruthy();
    // Also changed ones are of that skill, not of the next.
    await user.click(dialog.getByRole('button', { name: 'Remove group qa' }));
    await pick(user, dialog, 'sql-style');
    expect(checked(dialog)).toEqual(START);
    expect(dialog.queryByRole('button', { name: /^Remove group/ })).toBeNull();
  });

  it('an emptied field changes no settings, and the same skill can be chosen again', async () => {
    setup();
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'code-review');
    await user.click(dialog.getByRole('button', { name: 'Remove group qa' }));
    const field = dialog.getByRole('combobox', { name: 'Skill' });
    await user.clear(field);
    const names = () =>
      dialog
        .getAllByRole('button', { name: /^Remove group/, hidden: true })
        .map((b) => b.getAttribute('aria-label'));
    expect(names()).toEqual(['Remove group dev']);
    await pick(user, dialog, 'code-review');
    expect(names()).toEqual(['Remove group dev']);
    expect(await dialog.findByText(ALREADY)).toBeTruthy();
  });

  it('Escape in the field of the skill closes the window and does not clear the skill', async () => {
    setup();
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'sql-style');
    const field = dialog.getByRole<HTMLInputElement>('combobox', { name: 'Skill' });
    await user.click(dialog.getByRole('radio', { name: 'No, it is required' }));
    act(() => field.focus());
    await user.keyboard('{Escape}');
    expect(field.value).toBe('sql-style');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('announces the note in a region that is there before it', async () => {
    setup();
    const { user } = open();
    const dialog = await giveOut(user);
    const region = dialog.getAllByRole('status').find((el) => el.textContent === '')!;
    await pick(user, dialog, 'code-review');
    expect((await dialog.findByText(ALREADY)).closest('[role=status]')).toBe(region);
  });

  it('marks in the choice what is given out', async () => {
    setup();
    const { user } = open();
    const dialog = await giveOut(user);
    await user.click(dialog.getByRole('combobox', { name: 'Skill' }));
    await screen.findByRole('option', { name: 'sql-style' });
    expect(screen.getByRole('option', { name: 'code-review given out already' })).toBeTruthy();
  });

  it('without the list it does not say that a skill is new', async () => {
    setup();
    server.use(http.get('/api/baselines', () => errorResponse(500, 'internal')));
    const { user } = open();
    await screen.findByText('The list could not be loaded');
    const dialog = await giveOut(user);
    await pick(user, dialog, 'code-review');
    expect(
      dialog.getByText(
        'It is not known now whether this skill is given out already. If it is, this replaces who gets it.',
      ),
    ).toBeTruthy();
  });

  it('does not call a skill given out already while it is being given out', async () => {
    const { calls } = setup([review]);
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'sql-style');
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'dev{Enter}');
    await waitFor(() => expect(calls.checks).toHaveLength(1));
    // The save also waits for this one, after the list is there.
    const check = deferred();
    server.use(http.post('/api/baselines/:slug/check', () => check.promise));
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    await screen.findByRole('link', { name: 'sql-style', hidden: true });
    expect(dialog.getByRole('button', { name: 'Saving…' })).toBeTruthy();
    expect(dialog.queryByText(ALREADY)).toBeNull();
    check.resolve(errorResponse(500, 'internal'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('asks for a skill', async () => {
    const { calls } = setup();
    const { user } = open();
    const dialog = await giveOut(user);
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    const error = await dialog.findByText('Choose a skill');
    const field = dialog.getByRole('combobox', { name: 'Skill' });
    expect(field.getAttribute('aria-describedby')).toContain(error.id);
    expect(calls.puts).toEqual([]);
  });

  it('asks for a group or a person, and takes a group that is only typed', async () => {
    const { calls } = setup([]);
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'sql-style');
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    const error = await dialog.findByText('Choose at least one group or person');
    const field = dialog.getByRole('combobox', { name: 'Groups' });
    expect(field.getAttribute('aria-describedby')).toContain(error.id);
    expect(calls.puts).toEqual([]);
    await user.type(field, 'new-group');
    expect(dialog.queryByText('Choose at least one group or person')).toBeNull();
    // The suggestions hide the rest from a screen reader.
    await user.click(dialog.getByRole('button', { name: 'Give out', hidden: true }));
    await waitFor(() => expect(calls.puts).toHaveLength(1));
  });

  it('puts each refusal under its field', async () => {
    const refusals = [
      () => errorResponse(422, 'invalid_access', 'invalid group name'),
      () => errorResponse(422, 'invalid_request', 'access.groups.0: must not be empty'),
      () => errorResponse(422, 'invalid_access', 'unknown user x'),
      () => errorResponse(404, 'not_found', 'skill not found'),
      () => errorResponse(403, 'forbidden', 'admins only'),
    ];
    const { calls } = setup([], { put: () => refusals.shift()!() });
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'sql-style');
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'bad name{Enter}');
    const refused = async (text: string, field: string) => {
      await user.click(dialog.getByRole('button', { name: 'Give out' }));
      const error = await dialog.findByText(text);
      expect(
        dialog.getByRole('combobox', { name: field }).getAttribute('aria-describedby'),
      ).toContain(error.id);
      expect(error.id).not.toBe('');
    };
    await refused('invalid group name', 'Groups');
    await refused('must not be empty', 'Groups');
    await refused('unknown user x', 'People');
    await refused('skill not found', 'Skill');
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    expect((await dialog.findByRole('alert')).textContent).toContain('admins only');
    expect(calls.puts).toHaveLength(5);
  });

  it('takes a refusal of who gets it away once that is changed', async () => {
    setup([], { put: () => errorResponse(422, 'invalid_access', 'invalid group name') });
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'sql-style');
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'bad name{Enter}');
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    await dialog.findByText('invalid group name');
    // The refusal is not about this.
    await user.click(dialog.getByRole('radio', { name: 'No, it is required' }));
    expect(dialog.getByText('invalid group name')).toBeTruthy();
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), '{Backspace}');
    expect(dialog.queryByText('invalid group name')).toBeNull();
  });

  it('saves a group that is typed and not added', async () => {
    const { calls } = setup([]);
    const { user } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'sql-style');
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'new-group');
    // The suggestions hide the rest from a screen reader.
    await user.click(dialog.getByRole('button', { name: 'Give out', hidden: true }));
    await waitFor(() => expect(calls.puts).toHaveLength(1));
    expect(calls.puts[0]?.body).toEqual({
      access: { kind: 'groups', groups: ['new-group'] },
      mode: 'default',
    });
  });
});

describe('Change', () => {
  it('has the settings of the skill, warns whom the folder leaves out, and saves', async () => {
    const { calls } = setup();
    const { user } = open();
    const dialog = await change(user, 'code-review');
    expect(dialog.queryByRole('combobox', { name: 'Skill' })).toBeNull();
    expect(dialog.queryByText(ALREADY)).toBeNull();
    const warning = /The folder “General stuff” is not visible to the group qa/;
    expect(await dialog.findByText(warning)).toBeTruthy();
    await user.click(dialog.getByRole('button', { name: 'Remove group qa' }));
    await waitFor(() => expect(dialog.queryByText(warning)).toBeNull());
    await user.click(dialog.getByRole('radio', { name: 'Everyone' }));
    expect(
      await dialog.findByText(
        'It is given to everyone, but the folder “General stuff” is not visible to everyone: those who do not see it will not get the skill.',
      ),
    ).toBeTruthy();
    expect(calls.puts).toEqual([]);
    await user.click(dialog.getByRole('radio', { name: 'Yes, for themselves' }));
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Saved')).toBeTruthy();
    expect(calls.puts).toEqual([
      { slug: 'code-review', body: { access: { kind: 'all' }, mode: 'default' } },
    ]);
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByRole('button', { name: 'Change who gets code-review' }),
      ),
    );
  });

  it.each(['Groups', 'People'])('one Escape in the field %s closes the window', async (name) => {
    setup();
    server.use(http.get('/api/users', () => HttpResponse.json([])));
    const { user } = open();
    const dialog = await change(user, 'code-review');
    act(() => dialog.getByRole('combobox', { name }).focus());
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  const CHANGED =
    'Somebody else has changed who gets this skill. Save replaces that with what is here.';
  const NOT_GIVEN = 'This skill is no longer given out. Give out starts it again.';

  it('saves only what was changed here, and warns that it replaces what others did', async () => {
    const { world } = setup();
    const { user, queryClient } = open();
    const dialog = await change(user, 'code-review');
    const save = () => dialog.getByRole('button', { name: 'Save' });
    expect(save().hasAttribute('disabled')).toBe(true);
    world.given = [{ ...review, mode: 'default' }, deploy];
    await refreshed(queryClient);
    await waitFor(() => expect(checked(dialog)[1]).toBe('Yes, for themselves'));
    expect(dialog.queryByText(CHANGED)).toBeNull();
    expect(save().hasAttribute('disabled')).toBe(true);
    await user.click(dialog.getByRole('button', { name: 'Remove group qa' }));
    expect(save().hasAttribute('disabled')).toBe(false);
    await refreshed(queryClient);
    expect(dialog.queryByText(CHANGED)).toBeNull();
    world.given = [{ ...review, access: { kind: 'all' } }, deploy];
    await refreshed(queryClient);
    expect(await dialog.findByText(CHANGED)).toBeTruthy();
    // The same as here: nothing to replace.
    world.given = [
      { ...review, mode: 'default', access: { kind: 'groups', groups: ['dev'], users: [PERSON] } },
      deploy,
    ];
    await refreshed(queryClient);
    await waitFor(() => expect(dialog.queryByText(CHANGED)).toBeNull());
  });

  it('says that the skill is no longer given out, with the settings it had last', async () => {
    const { world, calls } = setup();
    const { user, queryClient } = open();
    const dialog = await change(user, 'code-review');
    world.given = [{ ...review, access: { kind: 'groups', groups: ['last'] } }, deploy];
    await refreshed(queryClient);
    await dialog.findByRole('button', { name: 'Remove group last' });
    world.given = [deploy];
    await refreshed(queryClient);
    expect(await dialog.findByText(NOT_GIVEN)).toBeTruthy();
    expect(dialog.getByRole('button', { name: 'Remove group last' })).toBeTruthy();
    expect(dialog.queryByRole('button', { name: 'Save' })).toBeNull();
    await user.click(dialog.getByRole('button', { name: 'Give out' }));
    await waitFor(() => expect(calls.puts).toHaveLength(1));
    expect(calls.puts[0]?.body).toEqual({
      access: { kind: 'groups', groups: ['last'] },
      mode: 'required',
    });
  });

  it('says when the settings may be out of date', async () => {
    setup();
    const { user, queryClient } = open();
    const dialog = await change(user, 'code-review');
    server.use(http.get('/api/baselines', () => errorResponse(500, 'internal')));
    await refreshed(queryClient);
    expect(
      await dialog.findByText(
        'The latest list could not be loaded: these settings may be out of date.',
      ),
    ).toBeTruthy();
  });

  it('says so when others give out the chosen skill first', async () => {
    const { world } = setup([review]);
    const { user, queryClient } = open();
    const dialog = await giveOut(user);
    await pick(user, dialog, 'sql-style');
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'mine{Enter}');
    world.given = [review, baseline({ skill: 'sql-style' })];
    await refreshed(queryClient);
    expect(
      await dialog.findByText(
        'This skill is given out already. Save replaces who gets it with what is here.',
      ),
    ).toBeTruthy();
    expect(dialog.getByRole('button', { name: 'Remove group mine', hidden: true })).toBeTruthy();
  });

  it('a refresh shows what others changed, until something is changed here', async () => {
    const { world } = setup();
    const { user, queryClient } = open();
    const dialog = await change(user, 'code-review');
    const refresh = async (groups: string[]) => {
      world.given = [{ ...review, access: { kind: 'groups', groups } }, deploy];
      await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.baselines }));
      await screen.findByText(groups.join(', '));
    };
    await refresh(['one', 'two']);
    expect(await dialog.findByRole('button', { name: 'Remove group two' })).toBeTruthy();
    // The suggestions hide the rest from a screen reader.
    await user.type(dialog.getByRole('combobox', { name: 'Groups' }), 'mine');
    await refresh(['three', 'four']);
    expect(dialog.getByRole('button', { name: 'Remove group two', hidden: true })).toBeTruthy();
    expect(dialog.queryByRole('button', { name: 'Remove group three', hidden: true })).toBeNull();
    expect(dialog.getByDisplayValue('mine')).toBeTruthy();
    // Another administrator stops giving it: what is here stays.
    world.given = [deploy];
    await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.baselines }));
    await waitFor(() =>
      expect(screen.queryByRole('link', { name: 'code-review', hidden: true })).toBeNull(),
    );
    expect(dialog.getByRole('button', { name: 'Remove group two', hidden: true })).toBeTruthy();
    expect(dialog.getByDisplayValue('mine')).toBeTruthy();
  });

  it('shows that the skill is gone, and Cancel forgets what was changed', async () => {
    setup(undefined, { put: () => errorResponse(404, 'not_found', 'skill not found') });
    const { user } = open();
    let dialog = await change(user, 'deploy-docker');
    await user.click(dialog.getByRole('radio', { name: 'No, it is required' }));
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect((await dialog.findByRole('alert')).textContent).toContain('skill not found');
    await user.click(dialog.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    dialog = await change(user, 'deploy-docker');
    expect(checked(dialog)).toEqual(['Everyone', 'Yes, for themselves']);
    expect(dialog.queryByRole('alert')).toBeNull();
  });

  it('stays open while it saves', async () => {
    const saved = deferred();
    setup(undefined, { put: () => saved.promise });
    const { user } = open();
    const dialog = await change(user, 'deploy-docker');
    await user.click(dialog.getByRole('radio', { name: 'No, it is required' }));
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await dialog.findByRole('button', { name: 'Saving…' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(dialog.getByRole('button', { name: 'Cancel' }).hasAttribute('disabled')).toBe(true);
    saved.resolve(new HttpResponse(null, { status: 204 }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });
});
