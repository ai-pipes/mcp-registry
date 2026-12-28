import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import {
  notifyManager,
  useIsMutating,
  useMutation,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query';
import {
  changeHidden,
  changeSubscription,
  type SubscriptionChange,
} from '@/api/artifactMutations.ts';
import { artifactKeys, readChoices, readSkillSet } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { reasonsOf, removable } from './reasons.ts';

const t = strings.skillSet.mine;

interface Mine {
  set: SkillSetEntry[];
  choices: SkillSetChoices;
}

/** What the server says after a step. */
interface Outcome extends Mine {
  /** The removal is taken back, and the archived folder of the skill gives nothing. */
  archived?: boolean;
}

/** Straight from the server: a query could join a request that left before the change. */
async function readMine(): Promise<Mine> {
  const [set, choices] = await Promise.all([readSkillSet(), readChoices()]);
  return { set, choices };
}

function reasonsIn({ set, choices }: Mine, slug: string) {
  const entry = set.find((e) => e.slug === slug);
  return entry && reasonsOf(entry, choices);
}

const cancelReads = (client: QueryClient) =>
  client.cancelQueries({ queryKey: artifactKeys.skillSet });

/** What is done one after another, and how far it got: a failure is told with what was done before. */
function progress() {
  let made: keyof typeof t.made | undefined;
  let reading = false;
  const change = async (what: typeof made, request: Promise<unknown>) => {
    await request;
    made = what;
  };
  return {
    subscribe: (skill: string) =>
      change('subscribed', changeSubscription({ action: 'subscribe', skill })),
    unsubscribe: (skill: string) =>
      change('unsubscribed', changeSubscription({ action: 'unsubscribe', skill })),
    hide: (slug: string) => change('hidden', changeHidden({ slug, hidden: true })),
    unhide: (slug: string) => change('shown', changeHidden({ slug, hidden: false })),
    async read(): Promise<Mine> {
      reading = true;
      const now = await readMine();
      reading = false;
      return now;
    },
    failureText(e: unknown): string {
      const error = artifactErrorText(e);
      if (made === undefined) return error;
      return `${t.made[made]} ${reading ? t.unchecked(error) : t.restFailed(error)}`;
    },
  };
}

interface Job {
  slug: string;
  /** What the person had chosen when it began. */
  before: SkillSetChoices;
  client: QueryClient;
  now: ReturnType<typeof progress>;
}

/**
 * Each step makes its changes and answers with what the server says after the last of them. Reads of
 * the page are cancelled before a second change too: one that began since would show the state
 * between the two.
 */
const steps = {
  async add({ slug, before, client, now }: Job): Promise<Outcome> {
    if (before.hidden.includes(slug)) {
      await now.unhide(slug);
      const mine = await now.read();
      if (reasonsIn(mine, slug)) return mine;
      await cancelReads(client);
      try {
        await now.subscribe(slug);
      } catch (e) {
        if (isApiError(e) && e.code === 'archived') return { ...mine, archived: true };
        throw e;
      }
      return now.read();
    }
    await now.subscribe(slug);
    return now.read();
  },
  async remove({ slug, before, client, now }: Job): Promise<Outcome> {
    if (before.skills.includes(slug)) {
      await now.unsubscribe(slug);
      const mine = await now.read();
      const reasons = reasonsIn(mine, slug);
      // Hiding would not take the rest out, and would keep the skill away after the folder is unfollowed.
      if (!reasons || !removable(reasons)) return mine;
      await cancelReads(client);
    }
    await now.hide(slug);
    return now.read();
  },
  async undoAdding({ slug, now }: Job): Promise<Outcome> {
    await now.unsubscribe(slug);
    return now.read();
  },
};

type Step = keyof typeof steps;

/** Says what the set shows, not what was asked for. */
function tell(step: Step, slug: string, now: Outcome) {
  const reason = reasonsIn(now, slug)?.[0];
  if (now.archived) notify.success(t.archived);
  else if (step === 'add') notify.success(reason ? t.added : t.addedNotServed);
  else if (!reason) notify.success(t.removed);
  else if (step === 'remove') notify.error(t.stays[reason]);
  else notify.success(t.stays[reason]);
}

type Answer<T> = PromiseSettledResult<T>;

function withChange(
  before: SkillSetChoices,
  { action, skill, folder }: SubscriptionChange,
): SkillSetChoices {
  const change = (list: string[], slug: string | undefined) =>
    slug === undefined
      ? list
      : [...list.filter((s) => s !== slug), ...(action === 'subscribe' ? [slug] : [])];
  return {
    ...before,
    skills: change(before.skills, skill),
    folders: change(before.folders, folder),
  };
}

/**
 * Both at once: one without the other would give a skill a reason it does not have. An answer that
 * did not come marks what is on the page as out of date. `made` is a change that went through: choices
 * that did not come still have it, or its button would offer it again.
 */
async function place(
  client: QueryClient,
  set: Answer<SkillSetEntry[]>,
  choices: Answer<SkillSetChoices>,
  made?: SubscriptionChange,
) {
  await cancelReads(client);
  const put = (queryKey: readonly string[], answer: Answer<unknown>, earlier?: SkillSetChoices) => {
    // A session that ended meanwhile has dropped its queries: leave no data of it to the next one.
    const query = client.getQueryCache().find({ queryKey, exact: true });
    if (!query) return;
    if (answer.status === 'fulfilled') {
      client.setQueryData(queryKey, answer.value);
      // Something else may have changed since the answer, and what was just put would hide it.
      void client.invalidateQueries({ queryKey, exact: true });
    } else {
      // Not left to a refetch: until its last attempt the page would take the old answer for the latest.
      query.setState({
        status: 'error',
        error: answer.reason,
        errorUpdateCount: query.state.errorUpdateCount + 1,
        errorUpdatedAt: Date.now(),
        isInvalidated: true,
        ...(earlier && { data: earlier }),
      });
    }
  };
  notifyManager.batch(() => {
    put(artifactKeys.skillSet, set);
    const before = client.getQueryData<SkillSetChoices>(artifactKeys.choices);
    put(artifactKeys.choices, choices, made && before && withChange(before, made));
  });
}

const show = (client: QueryClient, { set, choices }: Mine) =>
  place(client, { status: 'fulfilled', value: set }, { status: 'fulfilled', value: choices });

/**
 * Never rejects, and makes one attempt: what waits for it is not held up by a server that fails.
 * `made` is a change that went through.
 */
async function refresh(client: QueryClient, made?: SubscriptionChange) {
  const [set, choices] = await Promise.allSettled([readSkillSet(), readChoices()]);
  await place(client, set, choices, made);
}

async function run(client: QueryClient, { step, slug }: { step: Step; slug: string }) {
  const now = progress();
  try {
    // A read under way could answer between two changes, and the row would show that state.
    await cancelReads(client);
    const before =
      client.getQueryData<SkillSetChoices>(artifactKeys.choices) ?? (await readChoices());
    const outcome = await steps[step]({ slug, before, client, now });
    await show(client, outcome);
    tell(step, slug, outcome);
  } catch (e) {
    notify.error(now.failureText(e));
    await refresh(client);
  }
}

interface OneChange extends SubscriptionChange {
  /** What to say when it is made. */
  done: string;
}

async function changeOnce(client: QueryClient, { done, ...change }: OneChange) {
  let failure: unknown;
  try {
    await cancelReads(client);
    await changeSubscription(change);
  } catch (e) {
    failure = e;
  }
  await refresh(client, failure === undefined ? change : undefined);
  if (failure === undefined) notify.success(done);
  else notify.error(artifactErrorText(failure));
}

/** The mutation key of every change of the person's set. */
export const SKILL_SET_CHANGE = ['skill-set', 'mine'];

/**
 * One change of the person's set at a time, whichever button and page it comes from: a skill is
 * added or removed in several requests, and what they find must not change between them. `busy` and
 * the refusal of a second press hold for every button.
 */
function useOneChange<V>(change: (client: QueryClient, v: V) => Promise<void>) {
  const client = useQueryClient();
  const busy = useIsMutating({ mutationKey: SKILL_SET_CHANGE }) > 0;
  const { mutateAsync } = useMutation({
    mutationKey: SKILL_SET_CHANGE,
    mutationFn: (v: V) => change(client, v),
  });
  const start = async (v: V) => {
    // Asked of the client: `busy` is that of the last render, and a second press may come before the next.
    if (client.isMutating({ mutationKey: SKILL_SET_CHANGE }) === 0) await mutateAsync(v);
  };
  return { start, busy };
}

/**
 * Puts a skill into the person's set or takes it out, in as many requests as that needs. The set on
 * the page changes once, at the end. The promises never reject: every outcome is told in a toast.
 */
export function useMySkill() {
  const { start, busy } = useOneChange(run);
  const by = (step: Step) => (slug: string) => start({ step, slug });
  return { add: by('add'), remove: by('remove'), undoAdding: by('undoAdding'), busy };
}

/** One subscription, to a skill or a folder. The promise never rejects, as those of `useMySkill`. */
export function useSubscription() {
  const { start, busy } = useOneChange(changeOnce);
  return { change: start, busy };
}
