import type { AuditEntry, ServerView, UserSummary } from '@mcp/contracts';
import { useRef, type RefObject } from 'react';
import { queryKeys } from '@/api/queries.ts';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { Panel, PANEL_ALERT, PANEL_ROW, PanelEmpty, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatShortDateTime } from '@/lib/format.ts';
import { useGone } from '@/lib/useGone.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { changeText } from './changes.ts';

const t = strings.overview.changes;

/** Who made a change; null for a person whose name is not known. */
function actorName(
  { actorId, via }: AuditEntry,
  people: Map<string, string>,
  gone: boolean,
): string | null {
  if (actorId === null) return via === 'scim' ? t.identityProvider : t.system;
  return people.get(actorId) ?? (gone ? strings.overview.removedPerson : null);
}

/** The last records of the audit log that change something, in words. */
export function LastChanges({
  changes,
  servers,
  users,
  tellUsers,
  page,
}: {
  changes: Loaded<AuditEntry[]>;
  servers: Loaded<ServerView[]>;
  users: Loaded<UserSummary[]>;
  /** No other part of the page tells that the people could not be loaded. */
  tellUsers: boolean;
  page: RefObject<HTMLElement | null>;
}) {
  const panel = useRef<HTMLElement>(null);
  const names = {
    servers: new Map(servers.data?.map(({ slug, name }) => [slug, name])),
    people: new Map(users.data?.map(({ id, name }) => [id, name])),
  };
  const gone = useGone(users, {
    queryKey: queryKeys.users,
    answeredAt: changes.updatedAt,
    missing: changes.data?.some((c) => c.actorId !== null && !names.people.has(c.actorId)) ?? false,
  });
  const alert = { heir: panel, className: PANEL_ALERT };
  // Without the names a row would change under the eyes a moment later.
  const loading = [changes, servers, users].some((part) => part.loading && !part.retrying);
  const rows = loading ? [] : (changes.data ?? []);
  return (
    <Panel
      ref={panel}
      heir={page}
      title={t.title}
      action={
        <HandOverLink
          heir={panel}
          to="/admin/audit"
          className={buttonVariants({ variant: 'outline', size: 'sm' })}
        >
          {t.all}
        </HandOverLink>
      }
    >
      <PartAlert part={changes} failed={t.failed} stale={t.stale} {...alert} />
      {tellUsers && (
        <PartAlert
          part={users}
          failed={strings.overview.usersFailed}
          stale={strings.overview.usersStale}
          {...alert}
        />
      )}
      {(changes.loading || (loading && changes.data)) && <PanelLoading />}
      {rows.length > 0 && (
        <ul role="list">
          {rows.map((entry) => {
            const { what, target } = changeText(entry, names);
            const who = actorName(entry, names.people, gone);
            return (
              <li
                key={entry.id}
                className={cn(PANEL_ROW, 'flex-wrap justify-between gap-y-0.5 border-t py-2.75')}
              >
                <p className="min-w-0 wrap-anywhere">
                  <span className="font-semibold">{what}</span>
                  {target !== null && (
                    <>
                      {' '}
                      <VisibleText text={target} />
                    </>
                  )}
                </p>
                <p className="min-w-0 text-[0.8125rem] wrap-anywhere text-muted-foreground">
                  {who !== null && <VisibleText text={t.by(who)} />}
                  <time dateTime={entry.at}>{formatShortDateTime(entry.at)}</time>
                </p>
              </li>
            );
          })}
        </ul>
      )}
      {!loading && changes.known?.length === 0 && <PanelEmpty title={t.empty} hint={t.emptyHint} />}
    </Panel>
  );
}
