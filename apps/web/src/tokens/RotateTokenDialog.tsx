import { CreateTokenResponse, type RotateTokenRequest, type TokenSummary } from '@mcp/contracts';
import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { RotateCwIcon } from 'lucide-react';
import { useId, useState, type FormEvent, type ReactNode, type RefObject } from 'react';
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
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { ShownToken } from './CreateTokenDialog.tsx';

const t = strings.tokens;

const DEFAULT_GRACE_HOURS = '24';
const MAX_GRACE_HOURS = 720;

/**
 * `POST /api/tokens/:id/rotate`. As for "Create token", the new value goes to `onRotated` and
 * never into the mutation cache (`gcTime: 0`).
 */
function useRotateToken(listKey: QueryKey, onRotated: (created: CreateTokenResponse) => void) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, body }: { id: string; body: RotateTokenRequest }): Promise<void> => {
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
 * The rotation dialog for `token` (closed while null): how long the old token keeps working
 * (hours, default 24), then the new token with the same name, shown only here and only once.
 * It lives on the page, not in the token's row: the list refresh after a rotation may show the
 * old token dead and drop its row's actions, which must not take the one-time value with it.
 */
function RotateTokenDialog({
  token,
  listKey,
  onClose,
  fallbackFocus,
}: {
  token: TokenSummary | null;
  listKey: QueryKey;
  onClose: () => void;
  fallbackFocus: RefObject<HTMLElement | null> | undefined;
}) {
  const finalFocus = useReturnFocus(token !== null, fallbackFocus);
  const graceId = useId();
  const hintId = `${graceId}-hint`;
  const errorId = `${graceId}-error`;
  const [grace, setGrace] = useState(DEFAULT_GRACE_HOURS);
  const [graceError, setGraceError] = useState<string | null>(null);
  // Lives only in this component: gone when the dialog closes or the page is left.
  const [rotated, setRotated] = useState<CreateTokenResponse | null>(null);
  const rotate = useRotateToken(listKey, setRotated);

  function change(next: boolean) {
    if (next) return;
    if (rotate.isPending && rotated === null) return;
    setGrace(DEFAULT_GRACE_HOURS);
    setGraceError(null);
    setRotated(null);
    rotate.reset();
    onClose();
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (token === null) return;
    const trimmed = grace.trim();
    const value = Number(trimmed);
    if (!/^\d+$/.test(trimmed) || value > MAX_GRACE_HOURS) {
      setGraceError(t.graceHoursInvalid);
      return;
    }
    setGraceError(null);
    rotate.mutate({ id: token.id, body: { graceHours: value } });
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
    <Dialog open={token !== null} onOpenChange={change}>
      <DialogContent showCloseButton={false} finalFocus={finalFocus} className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {rotated ? t.rotatedTitle : <VisibleText text={t.rotateTitle(token?.name ?? '')} />}
          </DialogTitle>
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
  );
}

/**
 * Token rotation for a page that lists tokens: `actions` is the Rotate button for the rows
 * `canRotate` accepts (pass it to `TokenTable`), `dialog` the one rotation dialog to render
 * outside the table. Shared by `/tokens` and a service account's page. A page with a button of its
 * own calls `rotate`; `fallbackFocus` (`tabIndex={-1}`) takes the focus when the button that opened
 * the dialog is gone by its closing.
 */
export function useTokenRotation(
  listKey: QueryKey,
  canRotate: (token: TokenSummary) => boolean,
  fallbackFocus?: RefObject<HTMLElement | null>,
): {
  actions: (token: TokenSummary) => ReactNode;
  rotate: (token: TokenSummary) => void;
  dialog: ReactNode;
} {
  const [rotating, setRotating] = useState<TokenSummary | null>(null);
  return {
    actions: (token) =>
      canRotate(token) ? (
        <Button
          variant="outline"
          size="sm"
          aria-label={visibleText(t.rotateAria(token.name))}
          onClick={() => setRotating(token)}
        >
          <RotateCwIcon aria-hidden />
          {t.rotate}
        </Button>
      ) : null,
    rotate: setRotating,
    dialog: (
      <RotateTokenDialog
        token={rotating}
        listKey={listKey}
        onClose={() => setRotating(null)}
        fallbackFocus={fallbackFocus}
      />
    ),
  };
}
