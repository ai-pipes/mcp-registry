import type { UserSummary } from '@mcp/contracts';
import { ArrowLeftIcon, TriangleAlertIcon } from 'lucide-react';
import { Fragment, useRef, useState, type ReactNode, type RefObject } from 'react';
import { Link, Navigate, useParams } from 'react-router';
import { useUsers } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Panel } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { useReturnFocus } from '@/lib/focus.ts';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { useSetDisabled } from './mutations.ts';
import { personPath } from './people.ts';

const t = strings.users;

const KINDS = {
  person: { list: '/admin/users', back: t.title, texts: t },
  service: {
    list: '/admin/service-accounts',
    back: strings.serviceAccounts.title,
    texts: strings.serviceAccounts,
  },
};

type Page = RefObject<HTMLElement | null>;

/**
 * The page of one person or service account, found by the id of the address in the list of all: the
 * server has no answer about one. An id of the other kind leads to its own page.
 */
export function AccountPage({
  kind,
  children,
}: {
  kind: UserSummary['kind'];
  /**
   * The page of `user`; `known` when they are of the latest answer. `page` takes the focus of what
   * goes from it.
   */
  children: (user: UserSummary, known: boolean, page: Page) => ReactNode;
}) {
  const { id = '' } = useParams();
  const users = useLoaded(useUsers());
  const page = useRef<HTMLDivElement>(null);
  const { list, back, texts } = KINDS[kind];
  const user = users.data?.find((u) => u.id === id);
  if (user && user.kind !== kind) return <Navigate to={personPath(user)} replace />;

  let body = null;
  if (user) {
    // Another account is another page: a token shown once, or an open question, must not stay.
    body = <Fragment key={id}>{children(user, users.known !== undefined, page)}</Fragment>;
  } else if (users.loading || (users.known && users.retry.retrying)) {
    // The list may be of before they were there.
    body = (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  } else if (users.known) {
    body = <EmptyState title={texts.notFound} description={t.notFoundHint} />;
  } else if (users.data) {
    body = <EmptyState title={t.earlierNothingFound} description={t.earlierHint} />;
  }
  return (
    <div
      ref={page}
      tabIndex={-1}
      className="mx-auto flex w-full max-w-[1132px] flex-col gap-7 outline-none"
    >
      <Link
        to={list}
        className="-mb-2 inline-flex items-center gap-1.5 self-start text-muted-foreground underline-offset-4 hover:underline"
      >
        <ArrowLeftIcon aria-hidden className="size-4" />
        {back}
      </Link>
      <PartAlert part={users} failed={texts.failed} stale={t.pageStale} heir={page} />
      {body}
    </div>
  );
}

/** The wide panels, and beside them the narrow ones; under them where there is no room. */
export function AccountPanels({ children, aside }: { children: ReactNode; aside: ReactNode }) {
  return (
    <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_19.5rem]">
      <div className="flex min-w-0 flex-col gap-6">{children}</div>
      <div className="flex min-w-0 flex-col gap-4">{aside}</div>
    </div>
  );
}

/** Why the account does not work, and what would change that. */
export function AccountNote({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="flex gap-2.5 rounded-xl bg-warning-muted px-4.5 py-3.5">
      <TriangleAlertIcon aria-hidden className="mt-0.5 size-4.5 shrink-0 text-warning" />
      <div className="min-w-0">
        <p className="font-semibold">{title}</p>
        {children}
      </div>
    </div>
  );
}

/** The panel "Account": facts by name, and a remark under them. */
export function FactsPanel({
  facts,
  children,
}: {
  facts: [name: string, value: ReactNode][];
  children?: ReactNode;
}) {
  const panel = useRef<HTMLElement>(null);
  return (
    <Panel ref={panel} heir={panel} title={t.account.title}>
      <div className="flex flex-col gap-3 px-4 pb-5 text-[0.8125rem] md:px-6">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2">
          {facts.map(([name, value]) => (
            <Fragment key={name}>
              <dt className="text-muted-foreground">{name}</dt>
              <dd className="wrap-anywhere">{value}</dd>
            </Fragment>
          ))}
        </dl>
        {children}
      </div>
    </Panel>
  );
}

export function Day({ iso }: { iso: string }) {
  return (
    <time dateTime={iso} title={formatDateTime(iso)}>
      {formatShortDate(iso)}
    </time>
  );
}

const SWITCHES = {
  plain: t.turnOff,
  /** A lock that the identity provider cannot lift. */
  managed: t.blocking,
  service: strings.serviceAccounts.turnOff,
};

/**
 * The button that takes the access of an account away, after a question, or gives it back, and why
 * the latter failed. Whom the provider manages an administrator blocks and unblocks; one the provider
 * turned off can only be blocked.
 */
export function useAccessSwitch(
  user: UserSummary,
  page: Page,
): { button: ReactNode; failure: ReactNode } {
  const managed = user.directoryManaged === true;
  const s = SWITCHES[user.kind === 'service' ? 'service' : managed ? 'managed' : 'plain'];
  const setDisabled = useSetDisabled({ disabled: s.offToast, enabled: s.onToast });
  const [asking, setAsking] = useState(false);
  const finalFocus = useReturnFocus(asking, page);
  const lifts = managed ? user.blocked === true : user.disabled;
  // That of the question is told in it.
  const failed = setDisabled.isError && !setDisabled.variables.disabled;
  return {
    button: (
      <>
        {/* One button for both: it changes under the question, and has the focus after it. */}
        <Button
          variant="outline"
          className={lifts ? undefined : 'text-destructive'}
          disabled={setDisabled.isPending}
          focusableWhenDisabled
          onClick={() => {
            if (lifts) setDisabled.mutate({ id: user.id, disabled: false });
            else setAsking(true);
          }}
        >
          {lifts ? s.on : s.off}
        </Button>
        <ConfirmDialog
          trigger={null}
          open={asking}
          onOpenChange={setAsking}
          title={visibleText(s.title(user.name))}
          description={s.description}
          confirmLabel={s.off}
          destructive
          finalFocus={finalFocus}
          onConfirm={() => setDisabled.mutateAsync({ id: user.id, disabled: true })}
        />
      </>
    ),
    failure: failed && <ErrorAlert error={setDisabled.error} />,
  };
}
