import type { AccessInput, ArtifactKind, FolderPolicy } from '@mcp/contracts';
import { EyeIcon, PlusIcon, SquareCheckBigIcon, type LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { PANEL_ROW } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.artifactAccess.rules;

type People = { id: string; name: string }[] | undefined;

/**
 * Who an access lets in: the groups on one line, the people on another, for a group may be called
 * like a person. Somebody who is not among `people` shows as the id; without `people`, a number.
 */
export function Who({
  access,
  people,
  everyone,
}: {
  access: AccessInput;
  people: People;
  everyone: string;
}): ReactNode {
  if (access.kind === 'all') return <VisibleText text={everyone} />;
  const { groups, users = [] } = access;
  const names = people
    ? users.map((id) => people.find((p) => p.id === id)?.name || id).join(', ')
    : t.peopleOf(users.length);
  return (
    <>
      {groups.length > 0 && (
        <div>
          <VisibleText text={t.groupsOf(groups)} />
        </div>
      )}
      {users.length > 0 && (
        <div>
          <VisibleText text={names} />
        </div>
      )}
    </>
  );
}

function Rule({
  icon: Icon,
  label,
  hint,
  children,
}: {
  icon: LucideIcon;
  label: string;
  hint?: string | undefined;
  children: ReactNode;
}) {
  return (
    <li className={cn(PANEL_ROW, 'items-start border-t')}>
      <span
        aria-hidden
        className="grid size-9 shrink-0 place-items-center rounded-md bg-muted text-foreground"
      >
        <Icon className="size-4.5" />
      </span>
      <div className="min-w-0 flex-1 wrap-anywhere">
        <div className="text-[0.8125rem] text-muted-foreground">{label}</div>
        <div className="font-medium">{children}</div>
        {hint && <div className="mt-0.5 text-[0.8125rem] text-muted-foreground">{hint}</div>}
      </div>
    </li>
  );
}

/** The rules of a folder in words, for the folder itself or for one thing in it. */
export function RuleRows({
  policy,
  people,
  of,
  note,
  known = true,
  archived = false,
  moveSaid = false,
}: {
  policy: FolderPolicy;
  people: People;
  of: 'folder' | ArtifactKind;
  /** Under "Who sees it", in place of what is said there of a folder. */
  note?: string | undefined;
  /** The rules are not out of date: only then nobody is said to approve. */
  known?: boolean;
  /** Nothing can be published, moved or approved there now. */
  archived?: boolean;
  /** Another text beside these says who moves and archives after a restore. */
  moveSaid?: boolean;
}): ReactNode {
  const { visibility, publishers, review, reviewers } = policy;
  const what = of === 'folder' ? 'folder' : 'artifact';
  const reach = visibility.kind === 'all' ? t.open : t.closed;
  let approves: ReactNode = known ? t.nobody : t.nobodyBefore;
  let publishesHint: string | undefined = t.alsoMove[what];
  let approvesHint: string | undefined =
    of === 'folder' && review === 'required' && reviewers ? t.waits : undefined;
  if (archived) {
    // From an earlier answer it may be restored by now.
    const then = known ? t.archived : undefined;
    publishesHint =
      then && [then.publishes[what], ...(moveSaid ? [] : [then.alsoMove[what]])].join(' ');
    approvesHint = then?.[review === 'required' ? 'approves' : 'atOnce'][what];
  }
  if (review === 'required') {
    approves = reviewers ? (
      <Who access={reviewers} people={people} everyone={t.whoSees} />
    ) : (
      t.onlyAdmins
    );
  }
  return (
    <ul role="list">
      <Rule icon={EyeIcon} label={t.sees} hint={note ?? (of === 'folder' ? reach : undefined)}>
        <Who access={visibility} people={people} everyone={t.canSignIn} />
      </Rule>
      <Rule icon={PlusIcon} label={t.publishes[what]} hint={publishesHint}>
        <Who access={publishers} people={people} everyone={t.whoSees} />
      </Rule>
      <Rule icon={SquareCheckBigIcon} label={t.approves} hint={approvesHint}>
        {approves}
      </Rule>
    </ul>
  );
}
