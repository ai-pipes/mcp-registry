import type { AccessInput, ArtifactAccess, ArtifactView, FolderView } from '@mcp/contracts';
import type { ReactNode, RefObject } from 'react';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { VisibleText } from '@/components/VisibleText.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { addedTo, lostBy, sameAccess } from './accessText.ts';
import { OpensAlert } from './OpensAlert.tsx';
import { Who } from './RuleRows.tsx';
import { UnreachedWarnings } from './UnreachedWarnings.tsx';

const { rules, move: t, unpublished } = strings.artifactAccess;

/** The access now and after the move; the server tells it to administrators only. */
export interface AccessChange {
  now: ArtifactAccess;
  after: ArtifactAccess;
}

export interface Move {
  artifact: ArtifactView;
  /** The folder it is in, as far as it is known. */
  from: FolderView | undefined;
  to: FolderView;
  /** undefined for who is not an administrator. */
  access: AccessChange | undefined;
  /** Nothing of this is out of date. */
  known: boolean;
}

/**
 * Whether the move shows the artifact to everyone when only some see it now. A source the server
 * says nothing about counts as restricted, so the question is asked rather than skipped.
 */
export function opensToEveryone({ from, to, access }: Move): boolean {
  if (access) {
    const { now, after } = access;
    return (
      after.folder.policy.visibility.kind === 'all' && now.folder.policy.visibility.kind !== 'all'
    );
  }
  return to.audience === 'everyone' && from?.audience !== 'everyone';
}

/** Whether people and agents have it: a draft is seen by nobody because of its folder. */
export const isOut = ({ artifact, access }: Move): boolean =>
  access ? access.now.published : artifact.version !== null;

/** The lists of names in an access. Their order says nothing, nor does an empty one. */
const NAMES = new Set(['groups', 'users', 'people']);
const inOrder = (key: string, value: unknown): unknown => {
  if (!NAMES.has(key) || !Array.isArray(value)) return value;
  return value.length === 0 ? undefined : value.map((v) => JSON.stringify(v)).toSorted();
};

/** What people read before they agree to a move. When it differs, they have to read it again. */
export const readOf = ({ artifact, from, to, access }: Move): string =>
  JSON.stringify(
    [
      artifact.folder.slug,
      artifact.version !== null,
      artifact.pending !== null && artifact.pending !== undefined,
      [from?.audience, from?.review, from?.canReview],
      [to.audience, to.review],
      access && [
        [access.now.published, access.now.folder.policy],
        [access.after.published, access.after.folder.policy, access.after.baseline?.unreached],
      ],
    ],
    inOrder,
  );

interface Row {
  label: string;
  now: ReactNode;
  after: ReactNode;
  same: boolean;
}

const who = (access: AccessInput, { people }: ArtifactAccess, everyone: string) => (
  <Who access={access} people={people} everyone={everyone} />
);

function accessRows({ now, after }: AccessChange, seenBy: string, nobody: string): Row[] {
  const was = now.folder.policy;
  const will = after.folder.policy;
  const sameSeen = sameAccess(was.visibility, will.visibility);
  // "Everyone who sees it" are other people when others see it.
  const same = (a: AccessInput, b: AccessInput) =>
    sameAccess(a, b) && (a.kind !== 'all' || sameSeen);
  const approves = (of: ArtifactAccess) => {
    const { review, reviewers } = of.folder.policy;
    if (review === 'none') return nobody;
    return reviewers ? who(reviewers, of, t.whoSees(of.folder.name)) : rules.onlyAdmins;
  };
  return [
    {
      label: seenBy,
      now: who(was.visibility, now, rules.canSignIn),
      after: who(will.visibility, after, rules.canSignIn),
      same: sameSeen,
    },
    {
      label: t.publishedBy,
      now: who(was.publishers, now, t.whoSees(now.folder.name)),
      after: who(will.publishers, after, t.whoSees(after.folder.name)),
      same: same(was.publishers, will.publishers),
    },
    {
      label: t.approvedBy,
      now: approves(now),
      after: approves(after),
      same:
        was.review === will.review &&
        (was.review === 'none' ||
          (was.reviewers && will.reviewers
            ? same(was.reviewers, will.reviewers)
            : was.reviewers === will.reviewers)),
    },
  ];
}

const seen = (audience: NonNullable<FolderView['audience']>) =>
  audience === 'everyone' ? rules.canSignIn : t.some;

/** Without names. "The same" only where that is sure: "some" of two folders may be others. */
function plainRows({ from, to }: Move, seenBy: string, nobody: string): Row[] {
  const rows: Row[] = [];
  if (from?.audience && to.audience) {
    rows.push({
      label: seenBy,
      now: seen(from.audience),
      after: seen(to.audience),
      same: from.audience === 'everyone' && to.audience === 'everyone',
    });
  }
  if (from) {
    const approves = (f: FolderView) => (f.review === 'required' ? t.reviewer : nobody);
    rows.push({
      label: t.approvedBy,
      now: approves(from),
      after: approves(to),
      same: from.review === 'none' && to.review === 'none',
    });
  }
  return rows;
}

function Rows({ rows }: { rows: Row[] }) {
  if (rows.length === 0) return null;
  const cell = 'pr-3 pl-0 align-top wrap-anywhere whitespace-normal last:pr-0';
  const head = 'pr-3 pl-0 align-top whitespace-normal last:pr-0';
  return (
    <Table aria-label={t.change} className="text-sm">
      <TableHeader>
        <TableRow>
          <TableHead className={head} />
          <TableHead className={head}>{t.now}</TableHead>
          <TableHead className={head}>{t.after}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map(({ label, now, after, same }) => (
          <TableRow key={label}>
            <TableHead scope="row" className={head}>
              {label}
            </TableHead>
            <TableCell className={cell}>{now}</TableCell>
            <TableCell className={cell}>
              {same ? (
                <span className="text-muted-foreground">{t.same}</span>
              ) : (
                // The same words of other people: a second one in bold would say that it changes.
                <div className={cn(after !== now && 'font-medium')}>{after}</div>
              )}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

const names = (ids: string[], { people }: ArtifactAccess) =>
  ids.map((id) => people.find((p) => p.id === id)?.name || id);

/** Who stops and who starts seeing it, the groups and the people apart: they may have equal names. */
function seenChanges({ now, after }: AccessChange, to: string): string[] {
  const was = now.folder.policy.visibility;
  const will = after.folder.policy.visibility;
  const says: string[] = [];
  const lost = lostBy(was, will);
  if (lost === 'others') says.push(t.othersLose);
  else if (lost?.kind === 'groups') {
    if (lost.groups.length > 0) says.push(t.groupsLose(lost.groups, to));
    if (lost.users?.length) says.push(t.peopleLose(names(lost.users, now), to));
  }
  const added = addedTo(was, will);
  if (added?.kind === 'groups') {
    if (added.groups.length > 0) says.push(t.groupsGain(added.groups));
    if (added.users?.length) says.push(t.peopleGain(names(added.users, after)));
  }
  return says;
}

/** What becomes of a version that waits; undefined when none does. */
function waitingText({ artifact, from, to, access }: Move): string | undefined {
  // The server tells of it only its author and who may review in the folder.
  if (!artifact.pending) return access || from?.canReview ? undefined : t.mayWait;
  const review = access ? access.after.folder.policy.review : to.review;
  return review === 'required' ? t.waitingReviewed(to.name) : t.waitingNotReviewed;
}

/**
 * What the move changes. Somebody who is not an administrator learns only whether a folder is open
 * to everyone, never who sees it.
 */
export function MoveChanges({
  move,
  confirmed,
  onConfirmed,
  heir,
}: {
  move: Move;
  /** The person confirmed that everyone will see it. */
  confirmed: boolean;
  onConfirmed: (confirmed: boolean) => void;
  /** Takes the focus of the tick when a refresh takes the question away. */
  heir: RefObject<HTMLElement | null>;
}) {
  const { artifact, from, to, access, known } = move;
  const { kind, folder } = artifact;
  const published = isOut(move);
  const seenBy = published ? t.seenBy : t.seenOncePublished;
  const nobody = known ? rules.nobody : rules.nobodyBefore;
  const says: string[] = [];
  if (!published) says.push(unpublished);
  else if (access) says.push(...seenChanges(access, to.name));
  if (!access && from?.audience === 'restricted' && to.audience === 'restricted') {
    says.push(t.otherAudience);
  }
  if (published && kind === 'skill') says.push(t.followers(folder.name, to.name));
  const waiting = waitingText(move);
  if (waiting !== undefined) says.push(waiting);
  if (published) says.push(t.copies[kind]);
  const closedNow = published && (access !== undefined || from?.audience === 'restricted');
  const baseline = access?.after.baseline;
  return (
    <>
      <Rows rows={access ? accessRows(access, seenBy, nobody) : plainRows(move, seenBy, nobody)} />
      {says.length > 0 && (
        <ul
          role="list"
          className="flex list-disc flex-col gap-1.5 pl-4.5 text-[0.8125rem] wrap-anywhere text-muted-foreground"
        >
          {says.map((text) => (
            <li key={text}>
              <VisibleText text={text} />
            </li>
          ))}
        </ul>
      )}
      {baseline && <UnreachedWarnings folder={to.name} unreached={baseline.unreached} />}
      {opensToEveryone(move) && (
        <OpensAlert
          title={published ? t.opensTitle : t.opensTitleDraft}
          text={`${closedNow ? `${t.onlySomeNow(kind)} ` : ''}${t.opens(to.name)}`}
          label={published ? t.confirm(kind) : t.confirmDraft(kind)}
          confirmed={confirmed}
          onConfirmed={onConfirmed}
          heir={heir}
        />
      )}
    </>
  );
}
