import type { TokenSummary, UserSummary } from '@mcp/contracts';
import { PlusIcon } from 'lucide-react';
import { useRef, useState, type ReactNode } from 'react';
import { queryKeys, useUserTokens } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Panel, PANEL_ALERT, PanelFoot, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { Button } from '@/components/ui/button';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { formatDateTime, formatShortDate, formatShortDateTime } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { CreateTokenDialog } from '@/tokens/CreateTokenDialog.tsx';
import { expiringSoon, isLive, newestByName } from '@/tokens/lifetime.ts';
import { useTokenRotation } from '@/tokens/RotateTokenDialog.tsx';
import { useRevokeUserToken } from './mutations.ts';
import { personState } from './people.ts';

const t = strings.users.tokens;
const words = strings.tokens;

/** The day, or with `time` the minute; the title has it all. */
function When({ iso, time = false }: { iso: string; time?: boolean }) {
  return (
    <time
      dateTime={iso}
      title={formatDateTime(iso)}
      className={time ? undefined : 'whitespace-nowrap'}
    >
      {time ? formatShortDateTime(iso) : formatShortDate(iso)}
    </time>
  );
}

function TokenRow({
  token,
  known,
  state,
  actions,
}: {
  token: TokenSummary;
  /** `token` is of the latest answer: in an earlier one it may not have been used yet. */
  known: boolean;
  state: ReactNode;
  actions: ReactNode;
}) {
  return (
    <TableRow>
      <TableCell className="whitespace-normal wrap-anywhere @min-[760px]:min-w-50">
        <span className="font-semibold">
          <VisibleText text={token.name} />
        </span>
        <div className="text-[0.8125rem] text-muted-foreground">
          <span className="font-mono">{`${token.prefix}…`}</span> {t.created}{' '}
          <When iso={token.createdAt} />
        </div>
      </TableCell>
      <TableCell>{state}</TableCell>
      <TableCell
        data-label={t.columns.lastUsed}
        className="whitespace-normal text-muted-foreground"
      >
        {token.lastUsedAt !== null && <When iso={token.lastUsedAt} time />}
        {token.lastUsedAt === null && (known ? strings.users.never : strings.users.groupsUnknown)}
      </TableCell>
      <TableCell data-label={t.columns.expires} className="whitespace-normal text-muted-foreground">
        <When iso={token.expiresAt} />
      </TableCell>
      <TableCell>
        <div className="flex justify-end gap-2 @max-[760px]:justify-start">{actions}</div>
      </TableCell>
    </TableRow>
  );
}

/**
 * The tokens of a person or a service account: those that work, the others behind a button. A
 * service account that is on also gets new ones here. Another account needs another `key`: a value
 * shown once must not stay on the page of the next one.
 */
export function TokensPanel({
  user,
  known: userKnown,
}: {
  user: UserSummary;
  /** `user` is of the latest answer. */
  known: boolean;
}) {
  const panel = useRef<HTMLElement>(null);
  const tokens = useLoaded(useUserTokens(user.id), user.id);
  const [withOld, setWithOld] = useState(false);
  const [creating, setCreating] = useState(false);
  const now = new Date();
  const service = user.kind === 'service';
  const issues = service && !user.disabled;
  const rotation = useTokenRotation(
    queryKeys.anyUserTokens,
    (token) => issues && isLive(token, now),
    panel,
  );
  const revoke = useRevokeUserToken();
  // The dialog is not in the row: that goes behind the button, or away, before the dialog closes.
  const [revoking, setRevoking] = useState<TokenSummary | null>(null);
  const [asking, setAsking] = useState(false);
  const finalFocus = useReturnFocus(asking, panel);

  const all = tokens.data ?? [];
  const live = all.filter((token) => isLive(token, now));
  const old = all.filter((token) => !isLive(token, now));
  const soon = new Set(expiringSoon(newestByName(all, now), now).map(({ id }) => id));
  const shown = withOld ? [...live, ...old] : live;

  const stateOf = (token: TokenSummary) => {
    if (token.revokedAt !== null) {
      return (
        <>
          <StatusLabel tone="muted">{words.revoked}</StatusLabel>
          <div className="text-[0.8125rem] text-muted-foreground">
            <When iso={token.revokedAt} />
          </div>
        </>
      );
    }
    if (!isLive(token, now)) return <StatusLabel tone="muted">{words.expired}</StatusLabel>;
    if (personState(user) !== 'active') {
      if (userKnown) return <StatusLabel tone="muted">{t.notNow}</StatusLabel>;
      return <span className="text-muted-foreground">{strings.users.groupsUnknown}</span>;
    }
    if (soon.has(token.id)) return <StatusLabel tone="warning">{t.expiresSoon}</StatusLabel>;
    return <StatusLabel tone="success">{words.active}</StatusLabel>;
  };

  return (
    <Panel
      ref={panel}
      heir={panel}
      title={t.title}
      action={
        issues && (
          <HandOverButton heir={panel} onClick={() => setCreating(true)}>
            <PlusIcon aria-hidden />
            {words.create}
          </HandOverButton>
        )
      }
    >
      {!service && (
        <p className="px-4 pb-4 text-[0.8125rem] text-muted-foreground md:px-6">
          {t.browserAgents}
        </p>
      )}
      <PartAlert
        part={tokens}
        failed={t.failed}
        stale={t.stale}
        heir={panel}
        className={PANEL_ALERT}
      />
      {tokens.loading && <PanelLoading />}
      {tokens.data && live.length === 0 && (
        <p className="px-4 pb-5 text-muted-foreground md:px-6">
          {tokens.known ? t.none : t.earlierNone}
        </p>
      )}
      {shown.length > 0 && (
        <div className="@container">
          {/* Narrower gaps than a table has: both buttons of a row must fit. */}
          <Table className="@max-[760px]:table-stacked @min-[760px]:[&_:is(td,th):not(:first-child)]:pl-2">
            <TableHeader>
              <TableRow>
                <TableHead>{t.columns.name}</TableHead>
                <TableHead>{t.columns.state}</TableHead>
                <TableHead>{t.columns.lastUsed}</TableHead>
                <TableHead>{t.columns.expires}</TableHead>
                <TableHead>
                  <span className="sr-only">{t.columns.actions}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {shown.map((token) => (
                <TokenRow
                  key={token.id}
                  token={token}
                  known={tokens.known !== undefined}
                  state={stateOf(token)}
                  actions={
                    <>
                      {rotation.actions(token)}
                      {token.revokedAt === null && (
                        <Button
                          variant="ghost"
                          size="sm"
                          className="text-destructive"
                          aria-label={visibleText(t.revokeAria(token.name))}
                          onClick={() => {
                            setRevoking(token);
                            setAsking(true);
                          }}
                        >
                          {words.revoke}
                        </Button>
                      )}
                    </>
                  }
                />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {old.length > 0 && (
        <PanelFoot>
          <HandOverButton
            heir={panel}
            variant="ghost"
            aria-expanded={withOld}
            onClick={() => setWithOld(!withOld)}
          >
            {withOld ? t.hideOld : t.showOld(old.length)}
          </HandOverButton>
        </PanelFoot>
      )}
      {rotation.dialog}
      <ConfirmDialog
        trigger={null}
        open={asking}
        onOpenChange={setAsking}
        title={words.revokeTitle}
        description={<VisibleText text={words.revokeDescription(revoking?.name ?? '')} />}
        confirmLabel={words.revoke}
        destructive
        finalFocus={finalFocus}
        onConfirm={async () => {
          if (revoking) await revoke.mutateAsync(revoking.id);
        }}
      />
      {service && (
        <CreateTokenDialog
          open={creating}
          onOpenChange={setCreating}
          path={`/api/users/${encodeURIComponent(user.id)}/tokens`}
          listKey={queryKeys.anyUserTokens}
        />
      )}
    </Panel>
  );
}
