import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { BookmarkIcon } from 'lucide-react';
import { Link } from 'react-router';
import { useSetHidden, useSubscription } from '@/api/artifactMutations.ts';
import { useChoices, useSkillSet } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { notify } from '@/lib/notify.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.skillSet;

/** Runs a skill-set mutation and toasts its outcome; a refusal is toasted as the server sent it. */
async function attempt(action: () => Promise<unknown>, done: string) {
  try {
    await action();
    notify.success(done);
  } catch (e) {
    notify.error(artifactErrorText(e));
  }
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-2">
      <h2 className="text-xl font-semibold">{title}</h2>
      {children}
    </section>
  );
}

function Reasons({ entry, choices }: { entry: SkillSetEntry; choices: SkillSetChoices }) {
  const subscribed = choices.skills.includes(entry.slug);
  const viaFolder = choices.folders.includes(entry.folder.slug);
  const reasons: string[] = [];
  if (entry.required) reasons.push(t.reasons.required);
  if (subscribed) reasons.push(t.reasons.subscribed);
  if (viaFolder) reasons.push(t.reasons.folder(entry.folder.name));
  if (reasons.length === 0) reasons.push(t.reasons.default);
  return (
    <>
      {reasons.map((r) => (
        <Badge key={r} variant="secondary">
          {r}
        </Badge>
      ))}
    </>
  );
}

function Entry({ entry, choices }: { entry: SkillSetEntry; choices: SkillSetChoices }) {
  const subscription = useSubscription();
  const hidden = useSetHidden();
  const subscribed = choices.skills.includes(entry.slug);
  const defaultOnly =
    !entry.required && !subscribed && !choices.folders.includes(entry.folder.slug);

  return (
    <li className="flex flex-wrap items-center gap-2 rounded-lg border p-3">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <Link
            to={`/skills/${encodeURIComponent(entry.slug)}`}
            className="font-medium underline-offset-4 hover:underline"
          >
            {entry.name}
          </Link>
          <span className="text-xs text-muted-foreground">{t.version(entry.version)}</span>
          <span className="text-xs text-muted-foreground">{entry.folder.name}</span>
          <Reasons entry={entry} choices={choices} />
        </div>
        <p className="text-sm text-muted-foreground">{entry.description}</p>
        {entry.required && <p className="text-xs text-muted-foreground">{t.requiredHint}</p>}
      </div>
      {subscribed && (
        <Button
          variant="outline"
          disabled={subscription.isPending}
          onClick={() =>
            void attempt(
              () => subscription.mutateAsync({ action: 'unsubscribe', skill: entry.slug }),
              t.removed,
            )
          }
        >
          {t.remove}
        </Button>
      )}
      {defaultOnly && (
        <Button
          variant="outline"
          disabled={hidden.isPending}
          onClick={() =>
            void attempt(() => hidden.mutateAsync({ slug: entry.slug, hidden: true }), t.hidden)
          }
        >
          {t.hide}
        </Button>
      )}
    </li>
  );
}

function FolderEntry({ slug, name }: { slug: string; name: string }) {
  const subscription = useSubscription();
  return (
    <li className="flex items-center justify-between gap-2 rounded-lg border p-3">
      <span className="font-medium">{name}</span>
      <Button
        variant="outline"
        disabled={subscription.isPending}
        onClick={() =>
          void attempt(
            () => subscription.mutateAsync({ action: 'unsubscribe', folder: slug }),
            t.folderUnsubscribed,
          )
        }
      >
        {t.folderUnsubscribe}
      </Button>
    </li>
  );
}

function HiddenEntry({ slug }: { slug: string }) {
  const hidden = useSetHidden();
  return (
    <li className="flex items-center justify-between gap-2 rounded-lg border p-3">
      <span className="font-mono text-sm">{slug}</span>
      <Button
        variant="outline"
        disabled={hidden.isPending}
        onClick={() => void attempt(() => hidden.mutateAsync({ slug, hidden: false }), t.shown)}
      >
        {t.show}
      </Button>
    </li>
  );
}

/** `/my-skills`: the caller's skill set with why each skill is in it, and their own choices. */
export function MySkillsPage() {
  const set = useSkillSet();
  const choices = useChoices();
  // Folder names: the set's entries know them; a folder without a skill shows its slug.
  const names = new Map((set.data ?? []).map((e) => [e.folder.slug, e.folder.name]));

  let setBody;
  if (set.isError) setBody = <ErrorAlert message={artifactErrorText(set.error)} />;
  else if (set.data === undefined || choices.data === undefined) {
    setBody = choices.isError ? (
      <ErrorAlert message={artifactErrorText(choices.error)} />
    ) : (
      <Skeleton className="h-32 w-full" />
    );
  } else if (set.data.length === 0) {
    setBody = (
      <EmptyState
        icon={BookmarkIcon}
        title={t.empty}
        description={t.emptyHint}
        action={
          <Link to="/skills" className={cn(buttonVariants({ variant: 'outline' }))}>
            {t.browse}
          </Link>
        }
      />
    );
  } else {
    const loaded = choices.data;
    setBody = (
      <ul className="flex flex-col gap-2">
        {set.data.map((e) => (
          <Entry key={e.slug} entry={e} choices={loaded} />
        ))}
      </ul>
    );
  }

  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-6">
      <h1 className="text-2xl font-semibold">{t.title}</h1>
      <p className="text-sm text-muted-foreground">{t.explain}</p>
      <Section title={t.setTitle}>{setBody}</Section>
      <Section title={t.foldersTitle}>
        {choices.data === undefined ? null : choices.data.folders.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t.foldersEmpty}</p>
        ) : (
          <ul className="flex flex-col gap-2">
            {choices.data.folders.map((slug) => (
              <FolderEntry key={slug} slug={slug} name={names.get(slug) ?? slug} />
            ))}
          </ul>
        )}
      </Section>
      <Section title={t.hiddenTitle}>
        {choices.data === undefined ? null : choices.data.hidden.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t.hiddenEmpty}</p>
        ) : (
          <ul className="flex flex-col gap-2">
            {choices.data.hidden.map((slug) => (
              <HiddenEntry key={slug} slug={slug} />
            ))}
          </ul>
        )}
      </Section>
    </div>
  );
}
