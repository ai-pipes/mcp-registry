import type { TokenSummary } from '@mcp/contracts';
import type { QueryKey } from '@tanstack/react-query';
import { useState, type ReactNode, type RefObject } from 'react';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { PanelFoot, PanelLoading } from '@/components/Panel.tsx';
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
import { When } from '@/components/When.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { daysLeft, isLive, toRenew } from './lifetime.ts';
import { useTokenRotation } from './RotateTokenDialog.tsx';

const t = strings.tokens;

function TokenRow({
  token,
  known,
  lastDay,
  state,
  actions,
}: {
  token: TokenSummary;
  /** `token` is of the latest answer: in an earlier one it may not have been used yet. */
  known: boolean;
  /** It works for less than a day: the date alone does not tell until when. */
  lastDay: boolean;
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
        <When iso={token.expiresAt} time={lastDay} />
      </TableCell>
      <TableCell>
        <div className="flex justify-end gap-2 @max-[760px]:justify-start">{actions}</div>
      </TableCell>
    </TableRow>
  );
}

const QUESTION = (token: TokenSummary) => ({
  title: t.revokeTitle,
  description: isLive(token, new Date())
    ? t.revokeDescription(token.name)
    : t.revokeExpired(token.name),
});

/**
 * The inside of a panel with tokens, a failed request aside: those that work and, behind a button,
 * the others. Both dialogs are outside of the rows: a row goes behind the button, or away, before
 * its dialog closes, and must not take a value with it that is shown only once.
 */
export function TokenList({
  tokens,
  listKey,
  heir,
  canRenew,
  ownerState,
  none,
  earlierNone,
  question = QUESTION,
  onRevoke,
}: {
  tokens: Loaded<TokenSummary[]>;
  listKey: QueryKey;
  /** The panel (`tabIndex={-1}`): takes the focus of what goes from the list. */
  heir: RefObject<HTMLElement | null>;
  canRenew: boolean;
  /** In place of "Active" and "Expires soon" when the owner of the tokens is refused. */
  ownerState?: ReactNode;
  /** No token works: by the latest answer, and by an earlier one. */
  none: string;
  earlierNone: string;
  /** Before a token is revoked. */
  question?: (token: TokenSummary) => { title: string; description: string };
  /** Settles when the list is up to date. */
  onRevoke: (token: TokenSummary) => Promise<unknown>;
}): ReactNode {
  const [withOld, setWithOld] = useState(false);
  const now = new Date();
  const rotation = useTokenRotation(
    listKey,
    (token) => canRenew && isLive(token, now),
    heir,
    tokens.known,
  );
  const [revoking, setRevoking] = useState<TokenSummary | null>(null);
  const [asking, setAsking] = useState(false);
  const finalFocus = useReturnFocus(asking, heir);

  const all = tokens.data ?? [];
  const live = all.filter((token) => isLive(token, now));
  const old = all.filter((token) => !isLive(token, now));
  const soon = new Set(toRenew(all, now).map(({ id }) => id));
  const shown = withOld ? [...live, ...old] : live;
  const asked = revoking ? question(revoking) : { title: '', description: '' };

  const stateOf = (token: TokenSummary) => {
    if (token.revokedAt !== null) {
      return (
        <>
          <StatusLabel tone="muted">{t.revoked}</StatusLabel>
          <div className="text-[0.8125rem] text-muted-foreground">
            <When iso={token.revokedAt} />
          </div>
        </>
      );
    }
    if (!isLive(token, now)) return <StatusLabel tone="muted">{t.expired}</StatusLabel>;
    if (ownerState) return ownerState;
    if (soon.has(token.id)) return <StatusLabel tone="warning">{t.expiresSoon}</StatusLabel>;
    return <StatusLabel tone="success">{t.active}</StatusLabel>;
  };

  return (
    <>
      {tokens.loading && <PanelLoading />}
      {tokens.data && live.length === 0 && (
        <p className="px-4 pb-5 text-muted-foreground md:px-6">
          {tokens.known ? none : earlierNone}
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
                  lastDay={isLive(token, now) && daysLeft(token.expiresAt, now) === 0}
                  state={stateOf(token)}
                  actions={
                    <>
                      {rotation.actions(token)}
                      {token.revokedAt === null && (
                        <HandOverButton
                          heir={heir}
                          variant="ghost"
                          className="text-destructive"
                          aria-label={visibleText(t.revokeAria(token.name))}
                          onClick={() => {
                            setRevoking(token);
                            setAsking(true);
                          }}
                        >
                          {t.revoke}
                        </HandOverButton>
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
            heir={heir}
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
        title={visibleText(asked.title)}
        description={<VisibleText text={asked.description} />}
        confirmLabel={t.revoke}
        destructive
        finalFocus={finalFocus}
        onConfirm={async () => {
          if (revoking) await onRevoke(revoking);
        }}
      />
    </>
  );
}
