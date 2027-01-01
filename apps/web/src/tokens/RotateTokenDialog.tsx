import { CreateTokenResponse, type RotateTokenRequest, type TokenSummary } from '@mcp/contracts';
import type { QueryKey } from '@tanstack/react-query';
import { RotateCwIcon } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent, type ReactNode, type RefObject } from 'react';
import { api } from '@/api/client.ts';
import { Field } from '@/components/Field.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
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
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { ShownToken } from './CreateTokenDialog.tsx';
import { refusalOf, TokenFailure, useNewToken } from './newToken.tsx';

const t = strings.tokens;

const DEFAULT_GRACE_HOURS = '24';
const MAX_GRACE_HOURS = 720;

/** `POST /api/tokens/:id/rotate`. */
function useRotateToken(listKey: QueryKey, onRotated: (created: CreateTokenResponse) => void) {
  return useNewToken(
    ({ id, body }: { id: string; body: RotateTokenRequest }) =>
      api.post(`/api/tokens/${encodeURIComponent(id)}/rotate`, body, CreateTokenResponse),
    listKey,
    onRotated,
  );
}

/**
 * The rotation dialog for `token` (closed while null): how long the old token keeps working
 * (hours, default 24), then the new token with the same name, shown only here and only once.
 * It lives on the page, not in the token's row: the list refresh after a rotation may show the
 * old token dead and drop its row's actions, which must not take the one-time value with it. Nor does
 * a press outside of the dialog.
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
  fallbackFocus: RefObject<HTMLElement | null>;
}) {
  const finalFocus = useReturnFocus(token !== null, fallbackFocus);
  const input = useRef<HTMLInputElement>(null);
  const [grace, setGrace] = useState(DEFAULT_GRACE_HOURS);
  const [graceError, setGraceError] = useState<string>();
  // Lives only in this component: gone when the dialog closes or the page is left.
  const [rotated, setRotated] = useState<CreateTokenResponse | null>(null);
  const rotate = useRotateToken(listKey, setRotated);

  function change(next: boolean) {
    if (next) return;
    if (rotate.isPending && rotated === null) return;
    setGrace(DEFAULT_GRACE_HOURS);
    setGraceError(undefined);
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
      input.current?.focus();
      return;
    }
    setGraceError(undefined);
    rotate.mutate({ id: token.id, body: { graceHours: value } });
  }

  const refused = refusalOf(rotate.error, 'graceHours');
  useEffect(() => {
    if (refused !== undefined) input.current?.focus();
  }, [refused]);
  const name = token?.name ?? '';

  return (
    <Dialog open={token !== null} onOpenChange={change} disablePointerDismissal={rotated !== null}>
      <DialogContent showCloseButton={false} finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>
            <VisibleText text={rotated ? t.rotatedTitle(name) : t.rotateTitle(name)} />
          </DialogTitle>
          {!rotated && (
            <DialogDescription>
              <VisibleText text={t.rotateDescription(name)} />
            </DialogDescription>
          )}
        </DialogHeader>
        {rotated ? (
          <ShownToken token={rotated.token} onDone={() => change(false)} />
        ) : (
          <form className="flex flex-col gap-5" noValidate onSubmit={submit}>
            <Field label={t.graceHours} hint={t.graceHoursHint} error={graceError ?? refused}>
              {({ id, invalid, describedBy }) => (
                <Input
                  ref={input}
                  id={id}
                  value={grace}
                  inputMode="numeric"
                  aria-invalid={invalid}
                  aria-describedby={describedBy}
                  onChange={(e) => {
                    setGrace(e.target.value);
                    setGraceError(undefined);
                    if (refused !== undefined) rotate.reset();
                  }}
                />
              )}
            </Field>
            {rotate.isError && refused === undefined && (
              <TokenFailure error={rotate.error} title={t.rotateFailed} />
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={rotate.isPending}
                onClick={() => change(false)}
              >
                {strings.confirm.cancel}
              </Button>
              <Button type="submit" disabled={rotate.isPending} focusableWhenDisabled>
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
 * Token rotation, "Renew" to the person: `actions` is the button for the rows `canRotate` accepts,
 * `dialog` the one rotation dialog to render outside the rows. A page with a button of its own calls
 * `rotate`. `fallbackFocus` (`tabIndex={-1}`) takes the focus when the button goes, also while the
 * dialog is open.
 */
export function useTokenRotation(
  listKey: QueryKey,
  canRotate: (token: TokenSummary) => boolean,
  fallbackFocus: RefObject<HTMLElement | null>,
): {
  actions: (token: TokenSummary) => ReactNode;
  rotate: (token: TokenSummary) => void;
  dialog: ReactNode;
} {
  const [rotating, setRotating] = useState<TokenSummary | null>(null);
  return {
    actions: (token) =>
      canRotate(token) ? (
        <HandOverButton
          heir={fallbackFocus}
          variant="outline"
          aria-label={visibleText(t.rotateAria(token.name))}
          onClick={() => setRotating(token)}
        >
          <RotateCwIcon aria-hidden />
          {t.rotate}
        </HandOverButton>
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
