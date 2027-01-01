import type { MeResponse } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useEffectEvent, useRef, useState } from 'react';
import { Outlet, useLocation, useNavigate } from 'react-router';
import { api } from '@/api/client.ts';
import { isApiError, mayBeDone } from '@/api/errors.ts';
import { useAuthMethods } from '@/api/queries.ts';
import { Bar } from '@/components/Bar.tsx';
import { SoloActions, SoloLoading, SoloPage } from '@/components/SoloPage.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Button } from '@/components/ui/button';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { forgetRequest, takeRequest } from '@/oauth/pendingRequest.ts';
import { strings } from '@/strings.ts';
import { reloadSession, useAuth } from './AuthProvider.tsx';

const t = strings.login;

const PREFIX = '#link=';
const LOGIN_PATH = '/login';
const ME_KEY = ['auth', 'me'] as const;

function codeFrom(hash: string): string | null {
  if (!hash.startsWith(PREFIX)) return null;
  let code: string;
  try {
    code = decodeURIComponent(hash.slice(PREFIX.length));
  } catch {
    return null;
  }
  return code === '' ? null : code;
}

type Phase = 'idle' | 'waiting' | 'confirm' | 'sending' | 'disabled';

/** Who is signed in while the link is asked about. */
type Session = 'none' | 'unknown' | { name: string };

/**
 * Exchanges the one-time code of `<origin>/login#link=<code>` for a session. Sits above
 * `RequireAuth`. The fragment is honoured only on `/login` and is removed from the address at
 * once (the code never stays in the URL or the history). Nothing is sent until the person
 * presses the confirm button, whatever the session state: a link must never sign anyone in
 * silently (login CSRF: someone tricking a signed-out person into opening a link for the
 * attacker's account). A declined link sends nothing; one that did not work leaves a session that
 * exists (also one made meanwhile in another tab) untouched, and says so.
 */
export function LinkLogin() {
  const { hash, pathname, search } = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { status, me, sessionUnknown } = useAuth();
  const code = pathname === LOGIN_PATH ? codeFrom(hash) : null;
  const [phase, setPhase] = useState<Phase>(code !== null ? 'waiting' : 'idle');
  // The card stays as it was answered: the session may change while the link is being sent.
  const [answered, setAnswered] = useState<Session>('none');
  // Where the router was sent. The router applies a navigation in a React transition, so the
  // outlet stays hidden until the location really changed, or the route we are leaving (`/login`)
  // would render once more and redirect on its own.
  const [target, setTarget] = useState<string | null>(null);
  // What comes next takes the place of the card of a link.
  const [hadCard, setHadCard] = useState(false);
  const arrived = target !== null && pathname + search === target;
  // The code lives only here, from the moment it is read until it is sent or dropped.
  const held = useRef<string | null>(null);
  // Set when the code is taken, cleared once the fragment is gone: a code is read at most once
  // however often effects re-run (StrictMode, a re-render before the router drops the fragment).
  const taken = useRef(false);

  useEffect(() => {
    if (arrived) setTarget(null);
  }, [arrived]);

  useEffect(() => {
    if (code === null) {
      taken.current = false;
      return;
    }
    if (taken.current) return;
    taken.current = true;
    held.current = code;
    setPhase('waiting');
    void navigate({ pathname, search }, { replace: true });
  }, [code, pathname, search, navigate]);

  function finish(next: string) {
    setTarget(next);
    setHadCard(true);
    setPhase('idle');
    void navigate(next, { replace: true });
  }

  const send = useEffectEvent(async (link: string) => {
    setPhase('sending');
    let failure: unknown = null;
    try {
      await api.post('/api/auth/link', { code: link });
    } catch (e) {
      failure = e;
    }
    if (failure === null) {
      // A failed reload is not a sign-in error: the normal flow decides from `/`.
      try {
        await reloadSession(queryClient);
      } catch {
        // ignored on purpose
      }
      // A connection started in an MCP client goes on with its consent page; a request that
      // expired meanwhile is answered there.
      const request = takeRequest();
      finish(request === null ? '/' : `/consent?request=${encodeURIComponent(request)}`);
      return;
    }
    // Another tab may have signed in meanwhile, or a link whose answer was lost: a session that
    // exists now wins, and nothing of the one before is kept.
    try {
      await reloadSession(queryClient);
    } catch {
      // ignored on purpose: the cached state is used
    }
    const session = queryClient.getQueryState<MeResponse | null>(ME_KEY);
    if (session?.data != null) {
      forgetRequest(); // the consent request is not carried into a session that was only found
      // Who was signed in before is not who is signed in now, when that could not be read.
      const name = !session.isInvalidated ? visibleText(session.data.name) : null;
      notify.error(mayBeDone(failure) ? t.linkUnanswered(name) : t.linkRejected(name));
      finish('/');
      return;
    }
    const error = mayBeDone(failure)
      ? 'no_answer'
      : isApiError(failure)
        ? failure.code
        : 'internal';
    finish(`/?loginError=${encodeURIComponent(error)}`);
  });

  // The server may have sign-in links switched off (LOGIN_LINKS=off): then the code is dropped
  // without any request. A methods request that fails counts as links on; the server decides.
  const methods = useAuthMethods({ enabled: phase === 'waiting' });
  const linksOff = methods.data?.links === false;

  useEffect(() => {
    if (phase !== 'waiting' || status === 'loading' || held.current === null) return;
    if (methods.isPending) return;
    if (linksOff) {
      held.current = null;
      setPhase('disabled');
      return;
    }
    setPhase('confirm');
  }, [phase, status, methods.isPending, linksOff]);

  if (phase === 'disabled') return <LinksOff signedIn={me !== null} onBack={() => finish('/')} />;

  if (phase === 'confirm' || phase === 'sending') {
    const session: Session = sessionUnknown ? 'unknown' : me === null ? 'none' : { name: me.name };
    return (
      <ConfirmCard
        session={phase === 'sending' ? answered : session}
        sending={phase === 'sending'}
        onConfirm={() => {
          const link = held.current;
          held.current = null;
          if (link === null) return;
          setAnswered(session);
          void send(link);
        }}
        onCancel={() => {
          held.current = null;
          finish('/');
        }}
      />
    );
  }
  if (phase !== 'idle' || (target !== null && !arrived)) return <SoloLoading />;
  return <Outlet context={hadCard} />;
}

/** The button that gets the focus when the card opens. */
function useFirstFocus() {
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    button.current?.focus();
  }, []);
  return button;
}

function LinksOff({ signedIn, onBack }: { signedIn: boolean; onBack: () => void }) {
  const back = useFirstFocus();
  return (
    <SoloPage title={t.linksDisabledTitle}>
      <p>{t.linksDisabled}</p>
      <SoloActions>
        <Button ref={back} variant="outline" onClick={onBack}>
          {signedIn ? t.linksDisabledHome : t.linksDisabledBack}
        </Button>
      </SoloActions>
    </SoloPage>
  );
}

function ConfirmCard({
  session,
  sending,
  onConfirm,
  onCancel,
}: {
  session: Session;
  sending: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  // The safe choice gets the focus, so a stray Enter cannot sign anyone in.
  const safe = useFirstFocus();
  return (
    <SoloPage title={t.linkTitle}>
      <p>{t.linkHint}</p>
      {session === 'unknown' && <Bar>{t.linkSessionUnknown}</Bar>}
      {typeof session === 'object' && (
        <Bar>
          {t.linkSignedInAs}{' '}
          <b className="font-semibold">
            <VisibleText text={session.name} />
          </b>
          . {t.linkForOther}
        </Bar>
      )}
      <SoloActions>
        <Button disabled={sending} focusableWhenDisabled onClick={onConfirm}>
          {sending ? t.linkSending : t.switchConfirm}
        </Button>
        <Button ref={safe} variant="outline" disabled={sending} onClick={onCancel}>
          {session === 'none' ? t.linkCancel : t.switchCancel}
        </Button>
      </SoloActions>
      {/* On the card from the start: a region that comes with its text may not be read out. */}
      <p role="status" className="sr-only">
        {sending && t.linkSending}
      </p>
    </SoloPage>
  );
}
