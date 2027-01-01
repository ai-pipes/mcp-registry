import type { PersonServers, ServerView, UserSummary } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router';
import { whyOf } from '@/admin/users/access.ts';
import { personPath, personState } from '@/admin/users/people.ts';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { queryKeys, useGroups, useUsers, useUserServers } from '@/api/queries.ts';
import { CARD, NARROW_ALERT, PANEL_TITLE } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.servers.page.check;
const person = strings.artifactAccess;

const SMALL = 'text-[0.8125rem] wrap-anywhere text-muted-foreground';

/** What the gateway answered about one server, for an account that it lets in or not. */
function Answer({
  row,
  user,
  why,
  current,
}: {
  row: PersonServers[number];
  user: UserSummary;
  why: string;
  /** Neither the answer nor the person is out of date: only then is anything denied. */
  current: boolean;
}) {
  const { allowed, tools, toolCount } = row;
  const accountOff = personState(user) !== 'active';
  const can = allowed && !accountOff;
  if (!can && !current) {
    return <p className="text-muted-foreground">{strings.users.groupsUnknown}</p>;
  }
  return (
    <div className="flex flex-col gap-1 wrap-anywhere">
      <StatusLabel tone={can ? 'success' : 'muted'}>{can ? t.can : t.cannot}</StatusLabel>
      {accountOff && (
        <>
          <p>{t.accountOff}</p>
          {/* The server answers as if the account had its access back. */}
          <p>{t.later(strings.users.servers.later[user.kind], allowed)}</p>
        </>
      )}
      <p>
        <VisibleText text={why} />
      </p>
      {allowed && (
        <p className={SMALL}>
          {toolCount === 0 ? strings.overview.problems.hasNoTools : t.tools(tools, toolCount)}
        </p>
      )}
    </div>
  );
}

/** Whether one person or service account can use the server as it is saved, and why. */
export function ServerPersonCheck({
  server: { slug, status, access },
  user: id,
  onUser,
  unsaved,
}: {
  server: ServerView;
  user: string | undefined;
  onUser: (id: string | undefined) => void;
  /** Another access is chosen on the page and not saved. */
  unsaved: boolean;
}) {
  const field = useId();
  const part = useRef<HTMLElement>(null);
  const client = useQueryClient();
  const users = useLoaded(useUsers());
  const answer = useLoaded(useUserServers(id ?? '', { enabled: id !== undefined }), id);
  const user = users.data?.find((one) => one.id === id);
  const groups = useLoaded(useGroups({ enabled: user?.directoryManaged === true }));

  // An answer from before the page was opened, the person was chosen or the server was changed is
  // not about how it is now.
  const rule = JSON.stringify([status, access]);
  const [opened] = useState(() => Date.now());
  const [asked, setAsked] = useState({ id, rule, at: opened });
  if (asked.id !== id || asked.rule !== rule) setAsked({ id, rule, at: Date.now() });
  const askedRule = useRef(rule);
  useEffect(() => {
    if (askedRule.current === rule) return;
    askedRule.current = rule;
    if (id !== undefined) void client.invalidateQueries({ queryKey: queryKeys.userServers(id) });
  }, [client, id, rule]);

  const answered = answer.updatedAt >= asked.at;
  const usersCurrent = users.known !== undefined && users.updatedAt >= opened;
  const current = answer.known !== undefined && answered && usersCurrent;
  const waiting =
    id !== undefined && ((!answered && !answer.failure) || (!usersCurrent && !users.failure));
  const row = answered ? answer.data?.find((one) => one.slug === slug) : undefined;
  const name = user?.name || (id ?? '');
  const shown = id !== undefined && !waiting;
  return (
    <section
      ref={part}
      aria-labelledby={field}
      tabIndex={-1}
      // Not a control: it only holds the place of what goes from it.
      className={cn(CARD, 'flex min-w-0 flex-col gap-3 px-4 py-5 outline-none md:px-6')}
    >
      <h2 id={field} className={PANEL_TITLE}>
        {t.title}
      </h2>
      <PartAlert
        part={users}
        failed={person.peopleFailed}
        stale={strings.users.stale}
        heir={part}
        className={NARROW_ALERT}
      />
      <div className="flex flex-col gap-1.5">
        <Label
          htmlFor={`${field}-person`}
          className="leading-normal font-normal text-muted-foreground"
        >
          {t.field}
        </Label>
        <PeoplePicker
          id={`${field}-person`}
          single
          showHidden
          placeholder={person.checkPlaceholder}
          value={id === undefined ? [] : [id]}
          onChange={([picked]) => onUser(picked)}
          noMatch={users.known ? undefined : strings.groups.notEverybody}
        />
      </div>
      {id === undefined && <p className={SMALL}>{t.hint}</p>}
      {id !== undefined && (
        <PartAlert
          // Of another person it is another message.
          key={id}
          part={answer}
          failed={visibleText(person.personFailed(name))}
          stale={visibleText(person.personStale(name))}
          heir={part}
          className={NARROW_ALERT}
        />
      )}
      {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
      <div role="status" className="flex flex-col gap-2 empty:absolute">
        {waiting && (
          <>
            <span className="sr-only">{strings.common.loading}</span>
            <Skeleton className="h-16 w-full" />
          </>
        )}
        {shown && row && user && (
          <>
            {!current && (
              <p className={SMALL}>
                {person.asOf(
                  formatDateTime(
                    new Date(Math.min(answer.updatedAt, users.updatedAt)).toISOString(),
                  ),
                )}
              </p>
            )}
            <Answer
              row={row}
              user={user}
              why={whyOf(row, user, { userKnown: usersCurrent, groups: groups.known })}
              current={current}
            />
            {unsaved && <p className={SMALL}>{t.bySaved}</p>}
          </>
        )}
        {shown && current && !row && <p className="text-muted-foreground">{t.nothing}</p>}
      </div>
      {user && (
        <Link
          to={personPath(user)}
          className={cn(
            buttonVariants({ variant: 'outline', size: 'sm' }),
            'h-auto min-h-8 max-w-full self-start wrap-anywhere whitespace-normal',
          )}
        >
          <VisibleText text={person.openPerson(name)} />
        </Link>
      )}
    </section>
  );
}
