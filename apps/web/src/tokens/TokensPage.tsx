import { useMutation, useQueryClient } from '@tanstack/react-query';
import { KeyRoundIcon, LogOutIcon, PlusIcon, TriangleAlertIcon } from 'lucide-react';
import { useState } from 'react';
import { notify } from '@/lib/notify.ts';
import { api } from '@/api/client.ts';
import { queryKeys, useTokens } from '@/api/queries.ts';
import { endSession } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';
import { ConnectedClients } from './ConnectedClients.tsx';
import { CreateTokenDialog } from './CreateTokenDialog.tsx';
import { expiringSoon, isLive } from './lifetime.ts';
import { useTokenRotation } from './RotateTokenDialog.tsx';
import { TokenTable } from './TokenTable.tsx';

const t = strings.tokens;

function useRevokeToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(`/api/tokens/${encodeURIComponent(id)}`),
    onSuccess: () => client.invalidateQueries({ queryKey: queryKeys.tokens }),
  });
}

/** `/tokens`: the signed-in user's API tokens. */
export function TokensPage() {
  const tokens = useTokens();
  const revoke = useRevokeToken();
  const now = new Date();
  const rotation = useTokenRotation(queryKeys.tokens, (token) => isLive(token, now));
  const [open, setOpen] = useState(false);
  const client = useQueryClient();
  const createButton = (
    <Button onClick={() => setOpen(true)}>
      <PlusIcon aria-hidden />
      {t.create}
    </Button>
  );

  let body;
  if (tokens.isError) body = <ErrorAlert error={tokens.error} />;
  else if (tokens.data === undefined) body = <Skeleton className="h-32 w-full" />;
  else if (tokens.data.length === 0) {
    body = <EmptyState icon={KeyRoundIcon} title={t.empty} description={t.emptyHint} />;
  } else {
    const soon = expiringSoon(tokens.data, now);
    body = (
      <>
        {soon.length > 0 && (
          <Alert role="status">
            <TriangleAlertIcon aria-hidden />
            <AlertDescription>{t.expiringSoon(soon.length)}</AlertDescription>
          </Alert>
        )}
        <TokenTable
          tokens={tokens.data}
          now={now}
          actions={rotation.actions}
          onRevoke={async (id) => {
            await revoke.mutateAsync(id);
            notify.success(t.revokedToast);
          }}
        />
      </>
    );
  }

  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">{t.title}</h1>
        {createButton}
      </div>
      <p className="text-sm text-muted-foreground">{t.hint}</p>
      {body}
      {rotation.dialog}
      <ConnectedClients />
      <div className="flex flex-col gap-2 border-t pt-4">
        <p className="text-sm text-muted-foreground">{t.signOutEverywhereDescription}</p>
        <div>
          <ConfirmDialog
            trigger={
              <Button variant="outline">
                <LogOutIcon aria-hidden />
                {t.signOutEverywhere}
              </Button>
            }
            title={t.signOutEverywhereTitle}
            description={t.signOutEverywhereDescription}
            confirmLabel={t.signOutEverywhere}
            destructive
            onConfirm={() => endSession(client, '/api/auth/logout-all')}
          />
        </div>
      </div>
      <CreateTokenDialog
        open={open}
        onOpenChange={setOpen}
        path="/api/tokens"
        listKey={queryKeys.tokens}
      />
    </div>
  );
}
