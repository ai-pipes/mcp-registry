import type { ConnectionSummary, UserSummary } from '@mcp/contracts';
import { useQueryClient, type UseQueryResult } from '@tanstack/react-query';
import { useEffect, useRef, useState, type RefObject } from 'react';
import { isApiError } from '@/api/errors.ts';
import { queryKeys, useUserConnections } from '@/api/queries.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { Panel, PANEL_ALERT, PanelEmpty, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { When } from '@/components/When.tsx';
import { ConnectionsTable, useConnectCallback } from '@/connections/ConnectionsTable.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import {
  AccountNote,
  AccountPage,
  AccountPanels,
  FactsPanel,
  useAccessSwitch,
} from './AccountDetails.tsx';
import { AccountGroupsDialog } from './AccountGroupsDialog.tsx';
import { StateLabel } from './AccountList.tsx';
import { GroupsPanel } from './GroupsPanel.tsx';
import { ServersPanel } from './ServersPanel.tsx';
import { TokensPanel } from './TokensPanel.tsx';
import { WeekPanel } from './WeekPanel.tsx';

const t = strings.serviceAccounts;

/**
 * The services that need a sign-in of the account itself (`/api/users/:id/connections`): what the
 * Tools page is for a person, managed by the administrator.
 */
function SignInsPanel({
  account,
  query,
}: {
  account: UserSummary;
  query: UseQueryResult<ConnectionSummary[]>;
}) {
  const panel = useRef<HTMLElement>(null);
  const client = useQueryClient();
  const connections = useLoaded(query, account.id);
  const [failure, setFailure] = useState<unknown>(null);
  const { data } = connections;
  // So the server answers when the account is off, which this page may not know yet.
  const refused =
    connections.failure && isApiError(connections.failure) && connections.failure.status === 404
      ? connections.failure
      : null;
  const [checked, setChecked] = useState<Error | null>(null);
  useEffect(() => {
    if (!refused) return;
    void client
      .invalidateQueries({ queryKey: queryKeys.users, exact: true })
      .then(() => setChecked(refused));
  }, [client, refused]);
  const checking = refused !== checked && refused !== null;

  return (
    <Panel ref={panel} heir={panel} title={t.connections}>
      <p className="px-4 pb-4 text-[0.8125rem] text-muted-foreground md:px-6">
        {t.connectionsHint}
      </p>
      {failure !== null && (
        <ErrorAlert
          title={strings.connections.errorTitle}
          error={failure}
          className={PANEL_ALERT}
        />
      )}
      {!checking && (
        <PartAlert
          part={connections}
          failed={t.connectionsFailed}
          stale={t.connectionsStale}
          heir={panel}
          className={PANEL_ALERT}
        />
      )}
      {(connections.loading || checking) && <PanelLoading />}
      {data?.length === 0 &&
        (connections.known ? (
          <p className="px-4 pb-5 text-muted-foreground md:px-6">{t.noConnections}</p>
        ) : (
          <PanelEmpty title={strings.users.earlierEmpty} hint={strings.users.earlierHint} />
        ))}
      {/* A list that is only out of date stays: a token may be typed in it. */}
      {data && data.length > 0 && (
        <ConnectionsTable
          connections={data}
          target={{
            base: `/api/users/${encodeURIComponent(account.id)}/connections`,
            listKey: queryKeys.userConnections(account.id),
          }}
          onError={setFailure}
        />
      )}
    </Panel>
  );
}

function ServiceAccount({
  account,
  known,
  page,
}: {
  account: UserSummary;
  known: boolean;
  page: RefObject<HTMLElement | null>;
}) {
  const { button, failure } = useAccessSwitch(account, page);
  const [changing, setChanging] = useState(false);
  const connections = useUserConnections(account.id, { enabled: !account.disabled });
  // A sign-in to a service returns here with `?connected=` or `?error=`, also when the account was
  // turned off meanwhile.
  const callbackError = useConnectCallback(connections, t.connectErrors);
  return (
    <>
      <PageHeader
        title={<VisibleText text={account.name} />}
        description={t.pageDescription}
        actions={
          <>
            <StateLabel user={account} />
            {button}
          </>
        }
      />
      {failure}
      {callbackError !== null && (
        <ErrorAlert title={strings.connections.errorTitle} message={callbackError} />
      )}
      {account.disabled && <AccountNote title={t.offNote.title}>{t.offNote.hint}</AccountNote>}
      <AccountPanels
        aside={
          <>
            <WeekPanel user={account} />
            <GroupsPanel user={account} known={known} onChange={() => setChanging(true)} />
            <FactsPanel
              facts={[
                [
                  t.sub,
                  <span key="sub" className="font-mono">
                    <VisibleText text={account.sub} />
                  </span>,
                ],
                [t.created, <When key="created" iso={account.createdAt} />],
              ]}
            />
          </>
        }
      >
        <TokensPanel user={account} known={known} />
        {!account.disabled && <SignInsPanel account={account} query={connections} />}
        <ServersPanel user={account} known={known} />
      </AccountPanels>
      <AccountGroupsDialog
        account={account}
        open={changing}
        onOpenChange={setChanging}
        page={page}
      />
    </>
  );
}

/** `/admin/service-accounts/:id`: the tokens of one service account, its sign-ins and what it can use. */
export function ServiceAccountPage() {
  return (
    <AccountPage kind="service">
      {(account, known, page) => <ServiceAccount account={account} known={known} page={page} />}
    </AccountPage>
  );
}
