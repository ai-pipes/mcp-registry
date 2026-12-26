import type { UseQueryResult } from '@tanstack/react-query';
import { WrenchIcon } from 'lucide-react';
import { useRef, useState, type RefObject } from 'react';
import { queryKeys, useCatalog, useConnections } from '@/api/queries.ts';
import { closesPage, showsError } from '@/api/queryClient.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { ConnectDialog, type ConnectService } from '@/connections/ConnectDialog.tsx';
import { useConnectCallback } from '@/connections/ConnectionsTable.tsx';
import { useDisconnect, type ConnectionsTarget } from '@/connections/mutations.ts';
import { useReturnFocus } from '@/lib/focus.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { PAGE, ServiceRow } from './ServiceRow.tsx';
import { findServices, toServices, type Service } from './services.ts';

const t = strings.catalog;
const c = strings.connections;

const own: ConnectionsTarget = { base: '/api/connections', listKey: queryKeys.connections };

const SHOW = ['ready', 'need'] as const;
const isShow = (v: string) => SHOW.find((s) => s === v) ?? '';

type Results = RefObject<HTMLDivElement | null>;

/** The top of the page and the place of its list, also while an old address is on its way here. */
export function ToolsLoading() {
  return (
    <div className="flex w-full flex-col gap-7">
      <PageHeader title={t.title} description={t.hint} />
      <ListSkeleton />
    </div>
  );
}

function ListSkeleton() {
  return (
    <div role="status">
      <span className="sr-only">{strings.common.loading}</span>
      <Skeleton className="h-64 w-full rounded-xl" />
    </div>
  );
}

/**
 * What the page has of one of its two requests. A failure stays from the moment it is shown to the
 * next success: a new attempt would otherwise take the message away, with the focus on its button.
 */
function useLoaded<T>(query: UseQueryResult<T>) {
  const [failure, setFailure] = useState<Error | null>(null);
  const next = showsError(query) ? query.error : query.isSuccess ? null : failure;
  if (next !== failure) setFailure(next);
  const data = closesPage(query) ? undefined : query.data;
  const loading = data === undefined && failure === null;
  // An attempt has failed and another one follows: that takes seconds.
  return { data, failure, loading, retrying: loading && query.failureCount > 0 };
}

/** The region of the results is there while they load too: it keeps the place and takes the focus. */
function ServiceList({
  services,
  loading,
  listed,
  results,
  onSignIn,
  onDisconnect,
}: {
  services: Service[];
  loading: boolean;
  /** The catalog has answered, so no services means that there are none. */
  listed: boolean;
  results: Results;
  onSignIn: (service: Service) => void;
  onDisconnect: (service: Service) => void;
}) {
  const list = useListState({ show: SHOW });
  const q = list.q.trim();
  const { rows, ...paged } = paginate(
    findServices(services, q, isShow(list.filters.show)),
    list.page,
    PAGE,
  );
  let body = null;
  if (loading) {
    body = <ListSkeleton />;
  } else if (rows.length > 0) {
    body = (
      <div className="flex flex-col gap-3">
        {rows.map((found) => (
          <ServiceRow
            key={found.service.slug}
            {...found}
            q={q}
            heir={results}
            onSignIn={onSignIn}
            onDisconnect={onDisconnect}
          />
        ))}
      </div>
    );
  } else if (services.length > 0) {
    body = (
      <EmptyState
        title={t.nothingFound}
        description={t.nothingFoundHint}
        action={
          <Button
            variant="outline"
            onClick={() => {
              list.clear();
              // This button disappears: the focus stays with the list.
              results.current?.focus();
            }}
          >
            {t.clearFilters}
          </Button>
        }
      />
    );
  } else if (listed) {
    body = <EmptyState icon={WrenchIcon} title={t.empty} description={t.emptyHint} />;
  }
  const filled = !loading && services.length > 0;
  return (
    <>
      {filled && (
        <ListFilters
          search={{ label: t.search, value: list.q, onChange: list.setQ }}
          filters={[
            {
              name: 'show',
              label: t.show,
              any: t.showAll,
              value: list.filters.show,
              options: SHOW.map((value) => ({ value, label: t.showOnly[value] })),
              onChange: (v) => list.setFilter('show', v),
            },
          ]}
          active={list.active}
          onClear={list.clear}
        />
      )}
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        // Not a control: it only holds the place of what goes from the list.
        className="flex flex-col gap-7 outline-none"
      >
        {body}
        {filled && <ListPager {...paged} noun={t.noun} onPage={list.setPage} />}
      </div>
    </>
  );
}

/** The "Try again" of a request's alert. */
const retry = (query: UseQueryResult) => ({
  onRetry: () => void query.refetch(),
  retrying: query.isFetching,
  failures: query.errorUpdateCount,
});

/** What the sign-in dialog needs; null for a service that has no sign-in of the person's own. */
function toConnect({ slug, name, state, authKind }: Service): ConnectService | null {
  if (!authKind || state === 'shared' || state === 'unknown') return null;
  return { slug, name, authKind, status: state };
}

/** `/catalog`: the services a person's agents can use, their tools, and the person's sign-ins. */
export function ToolsPage() {
  const catalogQuery = useCatalog();
  const connectionsQuery = useConnections();
  const catalog = useLoaded(catalogQuery);
  const connections = useLoaded(connectionsQuery);
  const callbackError = useConnectCallback(connectionsQuery);

  const results = useRef<HTMLDivElement>(null);
  // Both dialogs keep their service: a refreshed or filtered list may no longer have it.
  const [connecting, setConnecting] = useState<ConnectService | null>(null);
  const [leaving, setLeaving] = useState({ name: '', slug: '', open: false, opening: 0 });
  const disconnect = useDisconnect(own);
  const returnFocus = useReturnFocus(leaving.open, results);

  const services = toServices(catalog.data, connections.data);
  // What one request brought does not wait for the other to end its attempts. An empty answer does:
  // the services may come with the other one.
  const loading = [catalog, connections].some(
    (part) => part.loading && !(part.retrying && services.length > 0),
  );
  // What the list on the page still waits for.
  let coming = null;
  if (!loading && catalog.retrying) coming = t.toolsComing;
  if (!loading && connections.retrying) coming = t.signInsComing;

  return (
    <div className="flex w-full flex-col gap-7">
      <PageHeader title={t.title} description={t.hint} />
      {callbackError !== null && <ErrorAlert title={c.errorTitle} message={callbackError} />}
      {catalog.failure && (
        <ListAlert
          title={catalog.data ? t.toolsStale : t.toolsFailed}
          error={catalog.failure}
          {...retry(catalogQuery)}
          results={results}
        />
      )}
      {connections.failure && (
        <ListAlert
          title={connections.data ? t.signInsStale : t.signInsFailed}
          error={connections.failure}
          {...retry(connectionsQuery)}
          results={results}
        />
      )}
      {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
      <p role="status" className="text-sm text-muted-foreground empty:absolute">
        {coming}
      </p>
      <ServiceList
        services={services}
        loading={loading}
        listed={catalog.data !== undefined}
        results={results}
        onSignIn={(service) => setConnecting(toConnect(service))}
        onDisconnect={({ name, slug }) =>
          setLeaving(({ opening }) => ({ name, slug, open: true, opening: opening + 1 }))
        }
      />
      <ConnectDialog
        service={connecting}
        target={own}
        fallbackFocus={results}
        onClose={() => setConnecting(null)}
        onSaved={(name) => notify.success(c.tokenSaved(name))}
      />
      <ConfirmDialog
        // A new question each time, without the error of the last one.
        key={leaving.opening}
        open={leaving.open}
        onOpenChange={(open) => setLeaving((now) => ({ ...now, open }))}
        finalFocus={returnFocus}
        title={c.disconnectTitle(leaving.name)}
        description={c.disconnectDescription}
        confirmLabel={c.disconnect}
        destructive
        onConfirm={async () => {
          await disconnect.mutateAsync(leaving.slug);
          notify.success(c.disconnected(leaving.name));
        }}
      />
    </div>
  );
}
