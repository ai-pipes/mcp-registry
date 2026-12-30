import type { ArtifactAccess, ArtifactView, PersonAccess } from '@mcp/contracts';
import { useId, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { personPath } from '@/admin/users/people.ts';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { useArtifactAccess } from '@/api/artifacts.ts';
import { useUsers } from '@/api/queries.ts';
import { ListAlert } from '@/components/ListAlert.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { StatusLabel, type StatusLabelProps } from '@/components/StatusLabel.tsx';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { keptFromAll, reasonsText } from './accessText.ts';
import { artifactErrorText } from './errors.ts';

const t = strings.artifactAccess;

interface Statement {
  tone: StatusLabelProps['tone'];
  says: string;
  why: string;
}

const joined = (...parts: string[]) => parts.filter((part) => part !== '').join(' ');

function sightOf(
  { sees, denied, managed, reasons }: PersonAccess,
  { published, folder }: ArtifactAccess,
): Statement {
  if (sees) {
    // The folder shows a draft to nobody: its reasons are not why.
    const admin = reasons.filter((reason) => reason.kind === 'admin');
    const because = reasonsText(published ? reasons : admin, t.reasons);
    return { tone: 'success', says: t.sees, why: because || (published ? '' : t.seesDraft) };
  }
  let why = '';
  if (denied === 'folder') why = t.denied.folder(folder.name);
  else if (denied === 'suspended' && managed) why = t.denied.suspendedManaged;
  else if (denied !== null) why = t.denied[denied];
  return { tone: 'destructive', says: t.seesNot, why };
}

/** Whether they get a skill that is given out. */
function giftOf({ baseline, sees, kind }: PersonAccess, access: ArtifactAccess): Statement {
  const kept = keptFromAll(access);
  if (baseline === null) {
    const canAdd = sees && kept === undefined && kind === 'person';
    return { tone: 'muted', says: t.notGiven, why: canAdd ? t.canAdd : '' };
  }
  // An administrator gets whatever is given out: that is the reason only when there is no other.
  const others = baseline.reasons.filter((reason) => reason.kind !== 'admin');
  const why = reasonsText(others.length > 0 ? others : baseline.reasons, t.givenReasons);
  if (!baseline.gets) {
    const because = joined(sees ? '' : t.getsNotWhy.notSeen, kept ? t.getsNotWhy[kept] : '');
    return { tone: 'warning', says: t.getsNot, why: because };
  }
  const removal = baseline.mode === 'required' ? t.cannotRemove : t.mayHaveRemoved;
  return { tone: 'success', says: t.gets, why: joined(why, removal) };
}

/** How fresh the person's groups are; a service account's are kept here. */
function groupsNote({ kind, managed, lastLoginAt }: PersonAccess): string {
  if (kind === 'service') return t.serviceGroups;
  if (managed) return t.managed;
  return lastLoginAt === null ? t.neverSignedIn : t.groupsAsOf(formatDateTime(lastLoginAt));
}

function Says({ tone, says, why }: Statement) {
  return (
    <div>
      <StatusLabel tone={tone}>{says}</StatusLabel>
      {why !== '' && (
        <p className="text-[0.8125rem] wrap-anywhere">
          <VisibleText text={why} />
        </p>
      )}
    </div>
  );
}

/** Whether one person or service account sees the artifact, why, and whether it is given to them. */
export function PersonCheck({
  artifact: { kind, slug },
  user,
  onUser,
}: {
  artifact: ArtifactView;
  user: string | undefined;
  onUser: (id: string | undefined) => void;
}): ReactNode {
  const id = useId();
  const part = useRef<HTMLElement>(null);
  const users = useLoaded(useUsers());
  const answer = useLoaded(
    useArtifactAccess(kind, slug, { user }, { enabled: user !== undefined }),
    user,
  );
  // People and groups change without any answer here: what came before this page was opened, or this
  // person was chosen, is not how it is now.
  const [asked, setAsked] = useState(() => ({ user, at: Date.now() }));
  if (asked.user !== user) setAsked({ user, at: Date.now() });
  const known = answer.known !== undefined && answer.updatedAt >= asked.at;
  const access = user === undefined ? undefined : answer.data;
  const person = access?.person;
  const name = users.data?.find((u) => u.id === user)?.name || person?.name || (user ?? '');
  return (
    <section
      ref={part}
      aria-labelledby={id}
      tabIndex={-1}
      // Not a control: it only holds the place of what goes from it.
      className={cn(CARD, 'flex min-w-0 flex-col gap-3 px-4 py-5 outline-none md:px-6')}
    >
      <h2 id={id} className={PANEL_TITLE}>
        {t.check}
      </h2>
      <PartAlert
        part={{ ...users, failure: users.data ? null : users.failure }}
        failed={t.peopleFailed}
        stale={t.peopleFailed}
        heir={part}
      />
      <div className="flex flex-col gap-1.5">
        <Label
          htmlFor={`${id}-person`}
          className="leading-normal font-normal text-muted-foreground"
        >
          {t.checkField(kind)}
        </Label>
        <PeoplePicker
          id={`${id}-person`}
          single
          showHidden
          placeholder={t.checkPlaceholder}
          value={user === undefined ? [] : [user]}
          onChange={([picked]) => onUser(picked)}
          members={user === undefined ? [] : [{ id: user, name }]}
          noMatch={users.known ? undefined : strings.groups.notEverybody}
        />
      </div>
      {user !== undefined && answer.failure && (
        <ListAlert
          // Of another person it is another message.
          key={user}
          title={visibleText(access ? t.personStale(name) : t.personFailed(name))}
          message={artifactErrorText(answer.failure)}
          {...answer.retry}
          results={part}
        />
      )}
      {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
      <div
        role="status"
        className="flex flex-col gap-3 not-empty:border-t not-empty:pt-3.5 empty:absolute"
      >
        {user !== undefined && answer.loading && (
          <>
            <span className="sr-only">{strings.common.loading}</span>
            <Skeleton className="h-20 w-full" />
          </>
        )}
        {access && person && (
          <>
            {!known && (
              <p className="text-[0.8125rem] text-muted-foreground">
                {t.asOf(formatDateTime(new Date(answer.updatedAt).toISOString()))}
              </p>
            )}
            <Says {...sightOf(person, access)} />
            {access.baseline !== null && <Says {...giftOf(person, access)} />}
            <p className="text-[0.8125rem] text-muted-foreground">{groupsNote(person)}</p>
          </>
        )}
      </div>
      {person && (
        <Link
          to={personPath(person)}
          className="w-fit font-medium wrap-anywhere text-brand-text underline-offset-4 hover:underline"
        >
          <VisibleText text={t.openPerson(name)} />
        </Link>
      )}
    </section>
  );
}
