import type { ConnectionSummary } from '@mcp/contracts';
import {
  useEffect,
  useId,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import { describeError, ErrorAlert } from '@/components/ErrorAlert.tsx';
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
import { useReturnFocus } from '@/lib/focus.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { useSavePat, useStartConnect, type ConnectionsTarget } from './mutations.ts';
import type { SignInPlace } from './signInPlace.ts';

const t = strings.connections;

export interface ConnectService {
  slug: string;
  name: string;
  authKind: ConnectionSummary['authKind'];
  /** Chooses the words: a first sign-in (also when omitted), an expired one or a working one. */
  status?: ConnectionSummary['status'];
}

interface ContentProps {
  service: ConnectService;
  target: ConnectionsTarget;
  /** Whether the dialog is still open: it stays on screen for a moment after it is closed. */
  isOpen: () => boolean;
  onClose: () => void;
}

function SignIn({
  service,
  target,
  place,
  isOpen,
  onClose,
}: ContentProps & { place: SignInPlace | undefined }) {
  const { slug, name, status = 'missing' } = service;
  const start = useStartConnect(target, isOpen, place);
  // After the answer too: the browser is on its way to the service.
  const leaving = start.isPending || start.isSuccess;
  // Back from there, the browser may show this very page again, as it was left.
  const { reset } = start;
  useEffect(() => {
    const onShow = (e: PageTransitionEvent) => {
      if (e.persisted) reset();
    };
    window.addEventListener('pageshow', onShow);
    return () => window.removeEventListener('pageshow', onShow);
  }, [reset]);
  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {status === 'missing' ? t.dialog.signInTitle(name) : t.dialog.signInAgainTitle(name)}
        </DialogTitle>
        <DialogDescription>{t.dialog.signInHint(name)}</DialogDescription>
      </DialogHeader>
      <p className="text-muted-foreground">{t.dialog.signInKept}</p>
      {start.isError && <ErrorAlert title={t.errorTitle} error={start.error} />}
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {strings.common.cancel}
        </Button>
        <Button
          type="button"
          disabled={leaving}
          focusableWhenDisabled
          onClick={() => start.mutate(slug)}
        >
          {leaving ? t.dialog.signingIn(name) : t.dialog.signIn(name)}
        </Button>
      </DialogFooter>
    </>
  );
}

const tokenTexts = {
  missing: { title: t.dialog.tokenTitle, hint: t.dialog.tokenHint, submit: t.connect },
  expired: {
    title: t.dialog.replaceTitle,
    hint: t.dialog.expiredHint,
    submit: t.dialog.replace,
  },
  ready: { title: t.dialog.replaceTitle, hint: t.dialog.replaceHint, submit: t.dialog.replace },
};

function TokenForm({
  service,
  target,
  isOpen,
  onClose,
  onSaved,
}: ContentProps & { onSaved: (name: string, slug: string) => void }) {
  const { slug, name, status = 'missing' } = service;
  const texts = tokenTexts[status];
  const id = useId();
  const errorId = `${id}-error`;
  const hintId = `${id}-hint`;
  // Lives only here: gone with the dialog.
  const [token, setToken] = useState('');
  const [error, setError] = useState<string | null>(null);
  const save = useSavePat(target);
  const saving = save.isPending;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    if (token === '') {
      setError(t.dialog.tokenRequired);
      return;
    }
    setError(null);
    // Awaited, not callbacks of `mutate`: those are not called once the dialog is gone, and an
    // answer that comes later must be told as well.
    try {
      await save.mutateAsync({ server: slug, token });
    } catch (failure) {
      const reason = describeError(failure);
      if (isOpen()) setError(reason);
      else notify.error(t.dialog.notSaved(name, reason));
      return;
    } finally {
      save.reset(); // it holds the token
    }
    onSaved(name, slug);
    if (isOpen()) onClose();
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>{texts.title(name)}</DialogTitle>
        <DialogDescription>{texts.hint(name)}</DialogDescription>
      </DialogHeader>
      <form className="flex flex-col gap-5" noValidate onSubmit={(e) => void submit(e)}>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={id}>{t.dialog.token(name)}</Label>
          <Input
            id={id}
            type="password"
            autoComplete="off"
            maxLength={4096}
            value={token}
            readOnly={saving}
            aria-invalid={error !== null || undefined}
            aria-describedby={error === null ? hintId : `${errorId} ${hintId}`}
            onChange={(e) => {
              setToken(e.target.value);
              setError(null);
            }}
          />
          {error !== null && (
            <p id={errorId} role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <p id={hintId} className="text-sm text-muted-foreground">
            {t.dialog.tokenKept}
          </p>
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            {/* Closing does not call back a token that is on its way. */}
            {saving ? strings.common.close : strings.common.cancel}
          </Button>
          <Button type="submit" disabled={saving} focusableWhenDisabled>
            {saving ? strings.common.saving : texts.submit}
          </Button>
        </DialogFooter>
      </form>
    </>
  );
}

/**
 * Signs a person in to `service` (closed while null): through the service's own page, or with a
 * personal token. The dialog keeps the service as it was when it opened, so a list refreshed
 * behind it changes nothing in it.
 *
 * It may be closed at any time. A sign-in page that is answered later is not opened; a token that
 * is already being sent is still saved, and `onSaved` is called or the refusal told in a toast.
 * `onSaved` comes with the answer, before `onClose`; the list is refreshed on its own. The button
 * that opened the dialog may go with that refresh: the page keeps the focus then (`useHandOverFocus`).
 */
export function ConnectDialog({
  service,
  target,
  place,
  onClose,
  onSaved,
  fallbackFocus,
}: {
  service: ConnectService | null;
  target: ConnectionsTarget;
  /** Where on Home the dialog is: the browser comes back there. Without it, to Tools. */
  place?: SignInPlace;
  onClose: () => void;
  onSaved: (name: string, slug: string) => void;
  /** Takes the focus (`tabIndex={-1}`) when the button that opened the dialog is gone by its closing. */
  fallbackFocus?: RefObject<HTMLElement | null>;
}): ReactNode {
  const slug = service?.slug ?? null;
  const [shown, setShown] = useState({ slug: null as string | null, service, opening: 0 });
  if (slug !== shown.slug) {
    setShown({
      slug,
      service: service ?? shown.service,
      opening: shown.opening + (service ? 1 : 0),
    });
  }

  const finalFocus = useReturnFocus(slug !== null, fallbackFocus);
  // The number of the open dialog, 0 for none: an answer to an earlier one must leave it alone.
  const openNow = useRef(0);
  useEffect(() => {
    openNow.current = slug === null ? 0 : shown.opening;
    return () => {
      openNow.current = 0;
    };
  }, [slug, shown.opening]);

  const content = shown.service && {
    service: shown.service,
    target,
    isOpen: () => openNow.current === shown.opening,
    onClose,
  };
  return (
    <Dialog open={service !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent showCloseButton={false} finalFocus={finalFocus}>
        {content?.service.authKind === 'oauth_user' && (
          <SignIn key={shown.opening} {...content} place={place} />
        )}
        {content?.service.authKind === 'pat_user' && (
          <TokenForm key={shown.opening} {...content} onSaved={onSaved} />
        )}
      </DialogContent>
    </Dialog>
  );
}
