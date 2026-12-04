import { CreateTokenResponse, type CreateTokenRequest } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { KeyRoundIcon, PlusIcon, TriangleAlertIcon } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';
import { notify } from '@/lib/notify.ts';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys, useTokens } from '@/api/queries.ts';
import { CopyField } from '@/components/CopyField.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';
import { TokenTable, expiringSoon } from './TokenTable.tsx';

const t = strings.tokens;

/** The command that registers the gateway in Claude Code with the given token. */
function connectCommand(token: string): string {
  return `claude mcp add --transport http mcp-registry ${window.location.origin}/mcp --header "Authorization: Bearer ${token}"`;
}

/**
 * `POST /api/tokens`. The plaintext token must not sit in the shared MutationCache (it would
 * outlive the dialog), so the result goes to `onCreated` and the mutation itself holds no data;
 * `gcTime: 0` drops the finished mutation as soon as nothing observes it.
 */
function useCreateToken(onCreated: (created: CreateTokenResponse) => void) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: CreateTokenRequest): Promise<void> => {
      onCreated(await api.post('/api/tokens', body, CreateTokenResponse));
    },
    gcTime: 0,
    // Not returned: the list refresh must not keep the mutation pending (and the dialog stuck).
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: queryKeys.tokens });
    },
  });
}

function useRevokeToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(`/api/tokens/${encodeURIComponent(id)}`),
    onSuccess: () => client.invalidateQueries({ queryKey: queryKeys.tokens }),
  });
}

/**
 * "Create token": a name, then the token and its connect command, shown only here and only
 * once. Closing the dialog forgets them.
 */
function CreateTokenDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const nameId = useId();
  const errorId = `${nameId}-error`;
  const daysId = `${nameId}-days`;
  const daysErrorId = `${daysId}-error`;
  const [name, setName] = useState('');
  const [nameError, setNameError] = useState(false);
  const [days, setDays] = useState('');
  const [daysError, setDaysError] = useState<string | null>(null);
  // Lives only in this component: gone when the dialog closes or the page is left.
  const [created, setCreated] = useState<CreateTokenResponse | null>(null);
  const create = useCreateToken(setCreated);

  function change(next: boolean) {
    // Only the request itself blocks closing: once the token is shown, Done always closes.
    if (create.isPending && created === null) return;
    onOpenChange(next);
    if (!next) {
      // forget the plaintext token as soon as the dialog closes
      setName('');
      setNameError(false);
      setDays('');
      setDaysError(null);
      setCreated(null);
      create.reset();
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (name.trim() === '') {
      setNameError(true);
      return;
    }
    setNameError(false);
    const trimmed = days.trim();
    if (trimmed === '') {
      setDaysError(null);
      create.mutate({ name: name.trim() });
      return;
    }
    const value = Number(trimmed);
    if (!/^\d+$/.test(trimmed) || !Number.isSafeInteger(value) || value < 1) {
      setDaysError(t.daysInvalid);
      return;
    }
    setDaysError(null);
    create.mutate({ name: name.trim(), days: value });
  }

  // The server alone knows the maximum (`API_TOKEN_MAX_DAYS`): its 422 text goes under the field.
  const serverDaysError =
    create.isError &&
    isApiError(create.error) &&
    create.error.status === 422 &&
    create.error.message.startsWith('days:')
      ? create.error.message
      : null;
  const shownDaysError = daysError ?? serverDaysError;

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent showCloseButton={false} className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{t.createTitle}</DialogTitle>
          {!created && <DialogDescription>{t.hint}</DialogDescription>}
        </DialogHeader>
        {created ? (
          <div className="flex flex-col gap-4">
            <div role="status" className="flex gap-2 rounded-lg border border-destructive/50 p-3">
              <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-destructive" />
              <div className="flex flex-col gap-1">
                <p className="font-medium">{t.shownOnce}</p>
                <p className="text-muted-foreground">{t.shownOnceHint}</p>
              </div>
            </div>
            <CopyField label={t.token} value={created.token} />
            <CopyField label={t.connectCommand} value={connectCommand(created.token)} />
            <DialogFooter>
              <Button type="button" onClick={() => change(false)}>
                {t.done}
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={nameId}>{t.name}</Label>
              <Input
                id={nameId}
                value={name}
                maxLength={100}
                placeholder={t.namePlaceholder}
                aria-invalid={nameError || undefined}
                aria-describedby={nameError ? errorId : undefined}
                onChange={(e) => setName(e.target.value)}
              />
              {nameError && (
                <p id={errorId} className="text-sm text-destructive">
                  {t.nameRequired}
                </p>
              )}
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={daysId}>{t.days}</Label>
              <Input
                id={daysId}
                value={days}
                inputMode="numeric"
                placeholder={t.daysPlaceholder}
                aria-invalid={shownDaysError !== null || undefined}
                aria-describedby={shownDaysError !== null ? daysErrorId : undefined}
                onChange={(e) => {
                  setDays(e.target.value);
                  setDaysError(null);
                  if (create.isError) create.reset();
                }}
              />
              {shownDaysError !== null && (
                <p id={daysErrorId} className="text-sm text-destructive">
                  {shownDaysError}
                </p>
              )}
            </div>
            {create.isError && serverDaysError === null && <ErrorAlert error={create.error} />}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={create.isPending}
                onClick={() => change(false)}
              >
                {strings.confirm.cancel}
              </Button>
              <Button type="submit" disabled={create.isPending}>
                {create.isPending ? t.submitting : t.submit}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** `/tokens`: the signed-in user's API tokens. */
export function TokensPage() {
  const tokens = useTokens();
  const revoke = useRevokeToken();
  const now = new Date();
  const [open, setOpen] = useState(false);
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
      <CreateTokenDialog open={open} onOpenChange={setOpen} />
    </div>
  );
}
