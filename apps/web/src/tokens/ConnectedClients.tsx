import { OAuthGrantList } from '@mcp/contracts';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { PlugIcon } from 'lucide-react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { formatDateTime } from '@/lib/format.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.oauth.clients;
const KEY = ['oauth', 'grants'] as const;

/**
 * MCP clients the person allowed through the consent page, with a revoke button each. With
 * `MCP_OAUTH=off` the server has no `/api/oauth/grants` (404): the section is not shown at all.
 */
export function ConnectedClients() {
  const client = useQueryClient();
  const grants = useQuery({
    queryKey: KEY,
    queryFn: () => api.get('/api/oauth/grants', OAuthGrantList),
  });
  const revoke = useMutation({
    mutationFn: (id: string) => api.delete(`/api/oauth/grants/${encodeURIComponent(id)}`),
    onSuccess: () => client.invalidateQueries({ queryKey: KEY }),
  });

  if (grants.isError && isApiError(grants.error) && grants.error.status === 404) return null;
  let body;
  if (grants.isError) body = <ErrorAlert error={grants.error} />;
  else if (grants.data === undefined) body = <Skeleton className="h-16 w-full" />;
  else if (grants.data.length === 0) {
    body = <EmptyState icon={PlugIcon} title={t.empty} description={t.emptyHint} />;
  } else {
    body = (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t.name}</TableHead>
            <TableHead>{t.connected}</TableHead>
            <TableHead>{t.lastUsed}</TableHead>
            <TableHead className="text-right">{t.actions}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {grants.data.map((g) => (
            <TableRow key={g.id}>
              <TableCell className="font-medium">{g.clientName}</TableCell>
              <TableCell>
                <time dateTime={g.startedAt}>{formatDateTime(g.startedAt)}</time>
              </TableCell>
              <TableCell>
                <time dateTime={g.lastUsedAt}>{formatDateTime(g.lastUsedAt)}</time>
              </TableCell>
              <TableCell className="text-right">
                <ConfirmDialog
                  trigger={
                    <Button variant="outline" size="sm">
                      {t.revoke}
                    </Button>
                  }
                  title={t.revokeTitle}
                  description={t.revokeDescription(g.clientName)}
                  confirmLabel={t.revoke}
                  destructive
                  onConfirm={async () => {
                    await revoke.mutateAsync(g.id);
                    notify.success(t.revokedToast);
                  }}
                />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    );
  }
  return (
    <section className="flex flex-col gap-2 border-t pt-4" aria-labelledby="connected-clients">
      <h2 id="connected-clients" className="text-lg font-semibold">
        {t.title}
      </h2>
      <p className="text-sm text-muted-foreground">{t.hint}</p>
      {body}
    </section>
  );
}
