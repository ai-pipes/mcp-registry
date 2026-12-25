import type { TokenSummary } from '@mcp/contracts';
import type { ReactNode } from 'react';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { formatDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';

const t = strings.tokens;

const DAY_MS = 24 * 60 * 60 * 1000;

/** Tokens within this many days of their expiry are called out on the page. */
const EXPIRING_SOON_DAYS = 14;

/** A token that still works: not revoked and not expired. */
export function isLive(token: TokenSummary, now: Date): boolean {
  return token.revokedAt === null && new Date(token.expiresAt).getTime() > now.getTime();
}

/** Live tokens (not revoked, not expired) that expire within 14 days. */
export function expiringSoon(tokens: TokenSummary[], now: Date): TokenSummary[] {
  return tokens.filter(
    (token) =>
      isLive(token, now) &&
      new Date(token.expiresAt).getTime() - now.getTime() <= EXPIRING_SOON_DAYS * DAY_MS,
  );
}

function When({ iso }: { iso: string }) {
  return <time dateTime={iso}>{formatDateTime(iso)}</time>;
}

function TokenRow({
  token,
  now,
  onRevoke,
  actions,
}: {
  token: TokenSummary;
  now: Date;
  onRevoke: (id: string) => void | Promise<void>;
  actions?: ((t: TokenSummary) => ReactNode) | undefined;
}) {
  const revoked = token.revokedAt !== null;
  const expired = !revoked && new Date(token.expiresAt).getTime() <= now.getTime();
  let status: string = t.active;
  if (revoked) status = t.revoked;
  else if (expired) status = t.expired;
  return (
    <TableRow>
      <TableCell className="font-medium">{token.name}</TableCell>
      <TableCell className="font-mono text-xs">{`${token.prefix}…`}</TableCell>
      <TableCell>
        <When iso={token.createdAt} />
      </TableCell>
      <TableCell>
        {token.lastUsedAt === null ? (
          <span className="text-muted-foreground">{t.never}</span>
        ) : (
          <When iso={token.lastUsedAt} />
        )}
      </TableCell>
      <TableCell>
        <When iso={token.expiresAt} />
      </TableCell>
      <TableCell>
        <Badge variant={revoked || expired ? 'secondary' : 'outline'}>{status}</Badge>
      </TableCell>
      <TableCell className="text-right">
        <div className="flex justify-end gap-2">
          {actions?.(token)}
          {!revoked && (
            <ConfirmDialog
              trigger={
                <Button variant="outline" size="sm">
                  {t.revoke}
                </Button>
              }
              title={t.revokeTitle}
              description={t.revokeDescription(token.name)}
              confirmLabel={t.revoke}
              destructive
              onConfirm={async () => {
                await onRevoke(token.id);
              }}
            />
          )}
        </div>
      </TableCell>
    </TableRow>
  );
}

/** The token list, shared by every page that lists someone's tokens. */
export function TokenTable({
  tokens,
  onRevoke,
  now,
  actions,
}: {
  tokens: TokenSummary[];
  onRevoke: (id: string) => void | Promise<void>;
  now?: Date;
  actions?: (t: TokenSummary) => ReactNode;
}) {
  const at = now ?? new Date();
  return (
    // Seven columns do not fit the page with the wide cells of the new design: Revoke was cut off.
    <Table className="[&_td]:px-2 [&_th]:px-2">
      <TableHeader>
        <TableRow>
          <TableHead>{t.columns.name}</TableHead>
          <TableHead>{t.columns.prefix}</TableHead>
          <TableHead>{t.columns.createdAt}</TableHead>
          <TableHead>{t.columns.lastUsedAt}</TableHead>
          <TableHead>{t.columns.expiresAt}</TableHead>
          <TableHead>{t.columns.status}</TableHead>
          <TableHead className="text-right">
            <span className="sr-only">{t.columns.actions}</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {tokens.map((token) => (
          <TokenRow key={token.id} token={token} now={at} onRevoke={onRevoke} actions={actions} />
        ))}
      </TableBody>
    </Table>
  );
}
