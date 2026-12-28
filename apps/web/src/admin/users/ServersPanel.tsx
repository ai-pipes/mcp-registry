import type { PersonServers, UserSummary } from '@mcp/contracts';
import { useRef, useState } from 'react';
import { Link } from 'react-router';
import { useGroups, useUserServers } from '@/api/queries.ts';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { Monogram } from '@/components/Monogram.tsx';
import { Panel, PANEL_ALERT, PanelEmpty, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { VisibleText } from '@/components/VisibleText.tsx';
import { paginate } from '@/lib/listState.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { whyText } from './access.ts';
import { groupsOf, personState } from './people.ts';

const t = strings.users.servers;
const list = strings.servers.list;

const PAGE = 10;
const CAN = 'yes';
const CANNOT = 'no';
const ACCESS = [
  { value: CAN, label: t.can },
  { value: CANNOT, label: t.cannot },
];

function ServerRow({
  server,
  known,
  why,
  accessLabel,
}: {
  server: PersonServers[number];
  known: boolean;
  why: string;
  /** Names the access on a phone, where the column has no heading. */
  accessLabel: string | undefined;
}) {
  const { slug, name, allowed, tools, toolCount } = server;
  // An earlier answer says what they could use, but does not deny the rest.
  const unknown = !allowed && !known;
  return (
    <TableRow>
      {/* The widths leave a short name whole and most reasons on one line, however long the others are. */}
      <TableCell className="whitespace-normal wrap-anywhere @min-[640px]:min-w-48">
        <div className="flex items-center gap-2.5">
          <Monogram name={name} />
          <Link
            to={`/admin/servers/${encodeURIComponent(slug)}`}
            title={slug}
            className="min-w-0 font-semibold underline-offset-4 hover:underline"
          >
            <VisibleText text={name} />
          </Link>
        </div>
      </TableCell>
      <TableCell data-label={accessLabel}>
        {unknown ? (
          <span className="text-muted-foreground">{strings.users.groupsUnknown}</span>
        ) : (
          <StatusLabel tone={allowed ? 'success' : 'muted'}>
            {allowed ? t.can : t.cannot}
          </StatusLabel>
        )}
      </TableCell>
      <TableCell
        className={cn(
          'whitespace-normal wrap-anywhere text-muted-foreground @min-[780px]:min-w-76',
          unknown && '@max-[640px]:hidden',
        )}
      >
        {unknown ? strings.common.empty : <VisibleText text={why} />}
      </TableCell>
      <TableCell
        data-label={t.columns.tools}
        className={cn(
          'text-right text-muted-foreground tabular-nums',
          !allowed && '@max-[640px]:hidden',
        )}
      >
        {allowed && t.tools(tools, toolCount)}
      </TableCell>
    </TableRow>
  );
}

/**
 * Every server, whether a person or a service account can use it, and why. The search, the filter
 * and the page are not in the address: another list of the page may have them there.
 */
export function ServersPanel({
  user,
  known: userKnown,
}: {
  user: UserSummary;
  /** `user` is of the latest answer. */
  known: boolean;
}) {
  const panel = useRef<HTMLElement>(null);
  const servers = useLoaded(useUserServers(user.id), user.id);
  const groups = useLoaded(useGroups());
  const [q, setQ] = useState('');
  const [access, setAccess] = useState('');
  const [page, setPage] = useState(1);

  const all = servers.data ?? [];
  const known = servers.known !== undefined;
  // The server answers as if the account had its access back.
  const later = personState(user) === 'active' ? undefined : t.later[user.kind];
  const usable = all.filter(({ allowed }) => allowed).length;
  const count =
    later === undefined ? t.count(usable, all.length) : t.countLater(later, usable, all.length);

  const managed = user.directoryManaged === true;
  const person = { managed, id: user.id, local: groupsOf(user, groups.data ?? []).local };
  const why = (server: PersonServers[number]) => {
    const { access: rule, allowed, status } = server;
    // Who manages the person decides which groups count, and only the groups of the gateway tell
    // who is in them.
    const certain =
      allowed ||
      status === 'disabled' ||
      (userKnown &&
        (!managed ||
          groups.known !== undefined ||
          rule.kind === 'all' ||
          !rule.groups.some((group) => group.startsWith('local:'))));
    return certain ? whyText(server, person) : strings.users.why.noAccess;
  };

  const text = q.trim().toLowerCase();
  const cannotTell = access === CANNOT && !known;
  const found = cannotTell
    ? []
    : all.filter(
        ({ name, slug, allowed }) =>
          [name, slug].some((s) => s.toLowerCase().includes(text)) &&
          (access === '' || (access === CAN) === allowed),
      );
  const { rows, ...paged } = paginate(found, page, PAGE);
  const first = (change: () => void) => {
    change();
    setPage(1);
  };

  let body;
  /** What the status under the list says in place of "0 servers". */
  let nothing: string | undefined;
  if (rows.length > 0) {
    body = (
      <div className="@container">
        <Table className="@max-[640px]:table-stacked">
          <TableHeader>
            <TableRow>
              <TableHead>{t.columns.server}</TableHead>
              <TableHead>{later ?? t.columns.access}</TableHead>
              <TableHead>{t.columns.why}</TableHead>
              <TableHead className="text-right">{t.columns.tools}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((server) => (
              <ServerRow
                key={server.slug}
                server={server}
                known={known}
                why={why(server)}
                accessLabel={later}
              />
            ))}
          </TableBody>
        </Table>
      </div>
    );
  } else if (cannotTell) {
    nothing = t.cannotTell;
    body = <PanelEmpty title={nothing} hint={t.cannotTellHint} />;
  } else if (known) {
    body = <PanelEmpty title={list.nothingFound} hint={list.nothingFoundHint} />;
  } else {
    nothing = strings.users.earlierNothingFound;
    body = <PanelEmpty title={nothing} hint={strings.users.earlierHint} />;
  }
  return (
    <Panel
      ref={panel}
      heir={panel}
      title={t.title}
      action={
        known &&
        userKnown &&
        all.length > 0 && <span className="text-muted-foreground">{count}</span>
      }
    >
      <PartAlert
        part={servers}
        failed={t.failed}
        stale={t.stale}
        heir={panel}
        className={PANEL_ALERT}
      />
      {servers.loading && <PanelLoading />}
      {servers.data?.length === 0 &&
        (known ? (
          <PanelEmpty title={strings.servers.empty} hint={t.emptyHint} />
        ) : (
          <PanelEmpty title={strings.users.earlierEmpty} hint={strings.users.earlierHint} />
        ))}
      {all.length > 0 && (
        <>
          <div className="px-4 pb-4 md:px-6">
            <ListFilters
              search={{ label: list.search, value: q, onChange: (v) => first(() => setQ(v)) }}
              filters={[
                {
                  name: 'access',
                  label: later ?? t.columns.access,
                  any: t.any,
                  value: access,
                  options: ACCESS,
                  onChange: (v) => first(() => setAccess(v)),
                },
              ]}
              active={q.trim() !== '' || access !== ''}
              onClear={() =>
                first(() => {
                  setQ('');
                  setAccess('');
                })
              }
            />
          </div>
          {body}
          <div className={cn(rows.length > 0 && 'border-t px-4 py-3 md:px-6')}>
            <ListPager
              {...paged}
              noun={list.noun}
              onPage={setPage}
              nothing={nothing}
              label={t.pages}
            />
          </div>
        </>
      )}
    </Panel>
  );
}
