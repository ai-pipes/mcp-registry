import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import {
  notifyManager,
  useIsMutating,
  useMutation,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query';
import { changeHidden, changeSubscription } from '@/api/artifactMutations.ts';
import { artifactKeys, readChoices, readSkillSet } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { reasonsOf, removable } from './reasons.ts';

const t = strings.skillSet.mine;

interface Mine {
  set: SkillSetEntry[];
  choices: SkillSetChoices;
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

/** Each step makes its changes and answers with what the server says after the last of them. */
const steps = {
  async add(slug: string, before: SkillSetChoices): Promise<Mine> {
    if (before.hidden.includes(slug)) {
      await changeHidden({ slug, hidden: false });
      const now = await readMine();
      if (reasonsIn(now, slug)) return now;
    }
    await changeSubscription({ action: 'subscribe', skill: slug });
    return readMine();
  },
  async remove(slug: string, before: SkillSetChoices): Promise<Mine> {
    if (before.skills.includes(slug)) {
      await changeSubscription({ action: 'unsubscribe', skill: slug });
      const now = await readMine();
      const reasons = reasonsIn(now, slug);
      // Hiding would not take the rest out, and would keep the skill away after the folder is unfollowed.
      if (!reasons || !removable(reasons)) return now;
    }
    await changeHidden({ slug, hidden: true });
    return readMine();
  },
  async undoAdding(slug: string): Promise<Mine> {
    await changeSubscription({ action: 'unsubscribe', skill: slug });
    return readMine();
  },
};

type Step = keyof typeof steps;

/** Says what the set shows, not what was asked for. */
function tell(step: Step, reason: keyof typeof t.stays | undefined) {
  if (step === 'add') notify.success(reason ? t.added : t.addedNotServed);
  else if (!reason) notify.success(t.removed);
  else if (step === 'remove') notify.error(t.stays[reason]);
  else notify.success(t.stays[reason]);
}

const cancelReads = (client: QueryClient) =>
  client.cancelQueries({ queryKey: artifactKeys.skillSet });

/** Both at once: one without the other would give a skill a reason it does not have. */
async function show(client: QueryClient, { set, choices }: Mine) {
  await cancelReads(client);
  // A session that ended meanwhile has dropped its queries: leave no data of it to the next one.
  const put = (key: readonly string[], data: unknown) =>
    client.getQueryState(key) && client.setQueryData(key, data);
  notifyManager.batch(() => {
    put(artifactKeys.skillSet, set);
    put(artifactKeys.choices, choices);
  });
}

async function run(client: QueryClient, step: Step, slug: string) {
  try {
    // A read under way could answer between two changes, and the row would show that state.
    await cancelReads(client);
    const before =
      client.getQueryData<SkillSetChoices>(artifactKeys.choices) ?? (await readChoices());
    const now = await steps[step](slug, before);
    await show(client, now);
    tell(step, reasonsIn(now, slug)?.[0]);
  } catch (e) {
    notify.error(artifactErrorText(e));
    try {
      await show(client, await readMine());
    } catch {
      await client.invalidateQueries({ queryKey: artifactKeys.skillSet });
    }
  }
}

const KEY = ['skill-set', 'mine'];

/**
 * Puts a skill into the person's set or takes it out, in as many requests as that needs. The set on
 * the page changes once, at the end. The promises never reject: every outcome is told in a toast.
 * `busy` and the refusal of a second press hold for every row and page, whichever has the hook.
 */
export function useMySkill() {
  const client = useQueryClient();
  const busy = useIsMutating({ mutationKey: KEY }) > 0;
  const { mutateAsync } = useMutation({
    mutationKey: KEY,
    mutationFn: ({ step, slug }: { step: Step; slug: string }) => run(client, step, slug),
  });
  const start = (step: Step) => async (slug: string) => {
    // Asked of the client: `busy` is that of the last render, and a second press may come before the next.
    if (client.isMutating({ mutationKey: KEY }) === 0) await mutateAsync({ step, slug });
  };
  return { add: start('add'), remove: start('remove'), undoAdding: start('undoAdding'), busy };
}
