import { CreateTokenResponse, type RotateTokenRequest, type TokenSummary } from '@mcp/contracts';
import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { RotateCwIcon } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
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
import { strings } from '@/strings.ts';
import { ShownToken } from './CreateTokenDialog.tsx';

const t = strings.tokens;

const DEFAULT_GRACE_HOURS = '24';
const MAX_GRACE_HOURS = 720;

/**
 * `POST /api/tokens/:id/rotate`. As for "Create token", the new value goes to `onRotated` and
 * never into the mutation cache (`gcTime: 0`).
 */
function useRotateToken(
  id: string,
  listKey: QueryKey,
  onRotated: (created: CreateTokenResponse) => void,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: RotateTokenRequest): Promise<void> => {
      onRotated(
        await api.post(`/api/tokens/${encodeURIComponent(id)}/rotate`, body, CreateTokenResponse),
      );
    },
    gcTime: 0,
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: listKey });
    },
  });
}

/**
 * "Rotate" on a live token's row: how long the old token keeps working (hours, default 24), then
 * the new token with the same name, shown only here and only once. Used on `/tokens` and on a
 * service account's page; `listKey` is the token list to refresh.
 */
export function RotateTokenDialog({ token, listKey }: { token: TokenSummary; listKey: QueryKey }) {
  const graceId = useId();
  const hintId = `${graceId}-hint`;
  const errorId = `${graceId}-error`;
  const [open, setOpen] = useState(false);
  const [grace, setGrace] = useState(DEFAULT_GRACE_HOURS);
  const [graceError, setGraceError] = useState<string | null>(null);
  // Lives only in this component: gone when the dialog closes or the page is left.
  const [rotated, setRotated] = useState<CreateTokenResponse | null>(null);
  const rotate = useRotateToken(token.id, listKey, setRotated);

  function change(next: boolean) {
    if (rotate.isPending && rotated === null) return;
    setOpen(next);
    if (!next) {
      setGrace(DEFAULT_GRACE_HOURS);
      setGraceError(null);
      setRotated(null);
      rotate.reset();
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    const trimmed = grace.trim();
    const value = Number(trimmed);
    if (!/^\d+$/.test(trimmed) || value > MAX_GRACE_HOURS) {
      setGraceError(t.graceHoursInvalid);
      return;
    }
    setGraceError(null);
    rotate.mutate({ graceHours: value });
  }

  const serverGraceError =
    rotate.isError &&
    isApiError(rotate.error) &&
    rotate.error.status === 422 &&
    rotate.error.message.startsWith('graceHours:')
      ? rotate.error.message
      : null;
  const shownError = graceError ?? serverGraceError;

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        aria-label={t.rotateAria(token.name)}
        onClick={() => change(true)}
      >
        <RotateCwIcon aria-hidden />
        {t.rotate}
      </Button>
      <Dialog open={open} onOpenChange={change}>
        <DialogContent showCloseButton={false} className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{rotated ? t.rotatedTitle : t.rotateTitle(token.name)}</DialogTitle>
            {!rotated && <DialogDescription>{t.rotateDescription}</DialogDescription>}
          </DialogHeader>
          {rotated ? (
            <ShownToken token={rotated.token} onDone={() => change(false)} />
          ) : (
            <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor={graceId}>{t.graceHours}</Label>
                <Input
                  id={graceId}
                  value={grace}
                  inputMode="numeric"
                  aria-invalid={shownError !== null || undefined}
                  aria-describedby={shownError !== null ? `${hintId} ${errorId}` : hintId}
                  onChange={(e) => {
                    setGrace(e.target.value);
                    setGraceError(null);
                    if (rotate.isError) rotate.reset();
                  }}
                />
                <p id={hintId} className="text-sm text-muted-foreground">
                  {t.graceHoursHint}
                </p>
                {shownError !== null && (
                  <p id={errorId} className="text-sm text-destructive">
                    {shownError}
                  </p>
                )}
              </div>
              {rotate.isError && serverGraceError === null && <ErrorAlert error={rotate.error} />}
              <DialogFooter>
                <Button
                  type="button"
                  variant="outline"
                  disabled={rotate.isPending}
                  onClick={() => change(false)}
                >
                  {strings.confirm.cancel}
                </Button>
                <Button type="submit" disabled={rotate.isPending}>
                  {rotate.isPending ? t.rotating : t.rotateSubmit}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}
