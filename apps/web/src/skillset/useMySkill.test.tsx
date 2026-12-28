import type { SkillSetChoices } from '@mcp/contracts';
import { act, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys, useChoices, useSkillSet } from '@/api/artifacts.ts';
import { skillSetEntry } from '../../test/fixtures.ts';
import { errorResponse, server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { reasonsOf } from './reasons.ts';
import { useMySkill } from './useMySkill.ts';

const SLUG = 'lint';
const ADDED = 'Added: your agents get this skill';
const REMOVED = 'Removed: your agents no longer get it by themselves';
const NOT_SERVED = 'Added, but your agents do not get it now: it is archived or not published.';
const REFUSED = 'refused by the server';

interface World extends SkillSetChoices {
  given: boolean;
  required: boolean;
  /** Archived or not published: in nobody's set. */
  served: boolean;
}

const refusal = () => errorResponse(403, 'forbidden', REFUSED);
const without = (list: string[]) => list.filter((s) => s !== SLUG);

/** Answers as the server does, by the rules of `ResolveSkillSet`, about one skill in the folder `ops`. */
function serve(start: Partial<World> = {}) {
  const world: World = {
    skills: [],
    folders: [],
    hidden: [],
    given: false,
    required: false,
    served: true,
    ...start,
  };
  const seen: string[] = [];
  /** Which request of a kind is refused: the name and its number, from 1. */
  const refuse = new Map<string, number>();
  const counts = new Map<string, number>();
  const refused = (name: string) => {
    const n = (counts.get(name) ?? 0) + 1;
    counts.set(name, n);
    return refuse.get(name) === n;
  };

  server.use(
    http.get('/api/skill-set', () => {
      seen.push('read');
      if (refused('read')) return refusal();
      const { given, required, served, skills, folders, hidden } = world;
      const inSet =
        served &&
        (required ||
          (given && !hidden.includes(SLUG)) ||
          skills.includes(SLUG) ||
          folders.includes('ops'));
      const folder = { slug: 'ops', name: 'Ops' };
      return HttpResponse.json(inSet ? [skillSetEntry({ slug: SLUG, folder, required })] : []);
    }),
    http.get('/api/skill-set/choices', () => {
      const { skills, folders, hidden } = world;
      return HttpResponse.json({ skills, folders, hidden });
    }),
    http.post('/api/skill-set/:action', async ({ request, params }) => {
      const action = String(params['action']);
      seen.push(`${action} ${await request.text()}`);
      if (refused(action)) return refusal();
      world.skills = [...without(world.skills), ...(action === 'subscribe' ? [SLUG] : [])];
      return new HttpResponse(null, { status: 204 });
    }),
    http.put('/api/skill-set/hidden/:slug', async ({ request, params }) => {
      const body = await request.text();
      seen.push(`hidden/${String(params['slug'])} ${body}`);
      if (refused('hidden')) return refusal();
      world.hidden = [...without(world.hidden), ...(body.includes('true') ? [SLUG] : [])];
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { world, seen, refuse };
}

const subscribe = 'subscribe {"skill":"lint"}';
const unsubscribe = 'unsubscribe {"skill":"lint"}';
const hide = 'hidden/lint {"hidden":true}';
const show = 'hidden/lint {"hidden":false}';

/** Renders a row with the hook; `shown` is every state of the row the person saw, in order. */
async function open(start: Partial<World> = {}) {
  const fake = serve(start);
  const shown: string[] = [];
  let hook!: ReturnType<typeof useMySkill>;
  function Row() {
    const set = useSkillSet();
    const choices = useChoices();
    hook = useMySkill();
    if (!set.data || !choices.data) return <p>loading</p>;
    const entry = set.data.find((e) => e.slug === SLUG);
    const state = entry ? reasonsOf(entry, choices.data).join('+') : 'none';
    if (shown.at(-1) !== state) shown.push(state);
    return (
      <>
        <p data-testid="row">{state}</p>
        <button type="button" disabled={hook.busy}>
          act
        </button>
      </>
    );
  }
  const app = renderWithApp(<Row />);
  await screen.findByTestId('row');
  fake.seen.length = 0;
  const run = (step: 'add' | 'remove' | 'undoAdding') => act(() => hook[step](SLUG));
  return { ...fake, ...app, shown, run, hook: () => hook };
}

/** A toast with a failure is in the page twice: once for screen readers. */
const told = async (text: string) =>
  expect((await screen.findAllByText(text)).length).toBeGreaterThan(0);

const idle = () =>
  waitFor(() => expect(screen.getByRole<HTMLButtonElement>('button').disabled).toBe(false));

describe('add', () => {
  it('subscribes', async () => {
    const { seen, shown, run } = await open();
    await run('add');
    await told(ADDED);
    expect(seen).toEqual([subscribe, 'read']);
    expect(shown).toEqual(['none', 'added']);
  });

  it('takes back the own removal of what an administrator gives, without a subscription', async () => {
    const { seen, shown, run } = await open({ given: true, hidden: [SLUG] });
    await run('add');
    await told(ADDED);
    expect(seen).toEqual([show, 'read']);
    expect(shown).toEqual(['none', 'given']);
  });

  it('subscribes after that when nobody gives the skill any more', async () => {
    const { seen, shown, run } = await open({ hidden: [SLUG] });
    await run('add');
    await told(ADDED);
    expect(seen).toEqual([show, 'read', subscribe, 'read']);
    expect(shown).toEqual(['none', 'added']);
  });

  it.each([[[]], [[SLUG]]])('says when agents do not get it all the same', async (hidden) => {
    const { run } = await open({ served: false, hidden });
    await run('add');
    await told(NOT_SERVED);
    expect(screen.queryByText(ADDED)).toBeNull();
  });

  it.each([
    ['the first write', 'hidden', 1, [show, 'read']],
    ['the read between', 'read', 2, [show, 'read', 'read']],
    ['the second write', 'subscribe', 1, [show, 'read', subscribe, 'read']],
  ])('a refusal of %s is shown and the set is read again', async (_name, what, n, requests) => {
    const { seen, refuse, run } = await open({ hidden: [SLUG] });
    refuse.set(what, n);
    await run('add');
    await told(REFUSED);
    expect(screen.queryByText(ADDED)).toBeNull();
    expect(seen).toEqual(requests);
  });
});

describe('remove', () => {
  it('unsubscribes', async () => {
    const { seen, shown, run } = await open({ skills: [SLUG] });
    await run('remove');
    await told(REMOVED);
    expect(seen).toEqual([unsubscribe, 'read']);
    expect(shown).toEqual(['added', 'none']);
  });

  it('hides what an administrator gives', async () => {
    const { seen, shown, run } = await open({ given: true });
    await run('remove');
    await told(REMOVED);
    expect(seen).toEqual([hide, 'read']);
    expect(shown).toEqual(['given', 'none']);
  });

  it('does both for what was added and is also given, and the row never says "given"', async () => {
    const { seen, shown, run } = await open({ given: true, skills: [SLUG] });
    await run('remove');
    await told(REMOVED);
    expect(seen).toEqual([unsubscribe, 'read', hide, 'read']);
    expect(shown).toEqual(['added', 'none']);
  });

  it('only unsubscribes from what is already hidden', async () => {
    const { seen, run } = await open({ given: true, skills: [SLUG], hidden: [SLUG] });
    await run('remove');
    await told(REMOVED);
    expect(seen).toEqual([unsubscribe, 'read']);
  });

  it.each([
    [{ required: true }, 'Your agents still get it: an administrator requires it.'],
    [{ folders: ['ops'] }, 'Your agents still get it: it is in a folder you follow.'],
    [
      { folders: ['ops'], hidden: [SLUG] },
      'Your agents still get it: it is in a folder you follow.',
    ],
  ])('does not hide or claim to have removed what stays anyway: %o', async (rest, text) => {
    const { seen, run } = await open({ skills: [SLUG], ...rest });
    await run('remove');
    await told(text);
    expect(screen.queryByText(REMOVED)).toBeNull();
    expect(seen).toEqual([unsubscribe, 'read']);
  });

  it('does not claim it when the skill was added elsewhere meanwhile', async () => {
    const { world, shown, run } = await open({ given: true });
    world.skills = [SLUG];
    await run('remove');
    await told('Your agents still get it: you added it.');
    expect(screen.queryByText(REMOVED)).toBeNull();
    expect(shown).toEqual(['given', 'added']);
  });

  it.each([
    ['the first write', 'unsubscribe', 1, [unsubscribe, 'read'], 'added'],
    ['the read between', 'read', 2, [unsubscribe, 'read', 'read'], 'given'],
    ['the second write', 'hidden', 1, [unsubscribe, 'read', hide, 'read'], 'given'],
  ])(
    'a refusal of %s is shown and the set is read again',
    async (_name, what, n, requests, row) => {
      const { seen, refuse, run } = await open({ given: true, skills: [SLUG] });
      refuse.set(what, n);
      await run('remove');
      await told(REFUSED);
      expect(screen.queryByText(REMOVED)).toBeNull();
      expect(seen).toEqual(requests);
      expect(screen.getByTestId('row').textContent).toBe(row);
    },
  );

  it('when the set cannot be read again either, what is shown is marked out of date', async () => {
    const { queryClient, run } = await open({ given: true });
    server.use(http.get('/api/skill-set', () => errorResponse(403, 'forbidden', REFUSED)));
    await run('remove');
    await told(REFUSED);
    expect(screen.queryByText(REMOVED)).toBeNull();
    expect(queryClient.getQueryState(artifactKeys.skillSet)?.status).toBe('error');
    await idle();
  });
});

describe('undoAdding', () => {
  it.each([
    [{ required: true }, 'Your agents still get it: an administrator requires it.', 'required'],
    [{ folders: ['ops'] }, 'Your agents still get it: it is in a folder you follow.', 'folder'],
    [{ given: true }, 'Your agents still get it: an administrator gives it to you.', 'given'],
    [{}, REMOVED, 'none'],
  ])('only unsubscribes and says why the skill stays: %o', async (rest, text, row) => {
    const { seen, run } = await open({ skills: [SLUG], ...rest });
    await run('undoAdding');
    await told(text);
    expect(seen).toEqual([unsubscribe, 'read']);
    expect(screen.getByTestId('row').textContent).toBe(row);
  });
});

it('a double press within one tick sends one request, and the buttons wait', async () => {
  const { seen, hook } = await open();
  let both!: Promise<unknown>;
  act(() => {
    both = Promise.all([hook().add(SLUG), hook().add(SLUG)]);
  });
  await waitFor(() => expect(hook().busy).toBe(true));
  await act(() => both);
  await idle();
  expect(seen).toEqual([subscribe, 'read']);
  expect(screen.getAllByText(ADDED)).toHaveLength(1);
});

it('an older read on its way does not bring the old set back', async () => {
  const { queryClient, run } = await open({ given: true });
  let answer!: () => void;
  const held = new Promise<void>((resolve) => {
    answer = resolve;
  });
  let asked = false;
  server.use(
    http.get(
      '/api/skill-set',
      async () => {
        asked = true;
        await held;
        return HttpResponse.json([skillSetEntry({ slug: SLUG })]);
      },
      { once: true },
    ),
  );
  void queryClient.invalidateQueries({ queryKey: artifactKeys.skillSet, exact: true });
  await waitFor(() => expect(asked).toBe(true));
  await run('remove');
  answer();
  await told(REMOVED);
  await waitFor(() => expect(queryClient.isFetching()).toBe(0));
  expect(screen.getByTestId('row').textContent).toBe('none');
});

it('leaves nothing in the cache of a session that ended meanwhile', async () => {
  const { queryClient, unmount, hook } = await open({ given: true });
  const { remove } = hook();
  unmount();
  queryClient.removeQueries();
  await remove(SLUG);
  expect(queryClient.getQueryCache().getAll()).toEqual([]);
});
