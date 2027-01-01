import { AuthorizationView, DecisionResponse } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { RefreshCwIcon } from 'lucide-react';
import { useCallback, useEffect, useEffectEvent, useId, useRef, useState } from 'react';
import { useSearchParams } from 'react-router';
import { api } from '@/api/client.ts';
import { isAnswerLost, isApiError, isNotFound } from '@/api/errors.ts';
import { recheckSession, useAuth } from '@/auth/AuthProvider.tsx';
import { Bar } from '@/components/Bar.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Facts } from '@/components/Facts.tsx';
import { SoloActions, SoloLoading, SoloPage } from '@/components/SoloPage.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Button } from '@/components/ui/button';
import { followClientRedirect } from '@/lib/navigate.ts';
import { shownAddress, shownHost } from '@/lib/shownHost.ts';
import { strings } from '@/strings.ts';
import { NotConnected } from './NotConnected.tsx';
import { takeRequest } from './pendingRequest.ts';

const t = strings.oauth;

/** The account may not connect agents. A 403 of a proxy or about the origin says nothing of that. */
const isForbidden = (e: unknown) => isApiError(e) && e.status === 403 && e.code === 'forbidden';

/** The decision may have been taken: no answer of the gateway came, also when a proxy made up a 5xx. */
const isUnsure = (e: unknown) => isAnswerLost(e) || (isApiError(e) && /^http_5\d\d$/.test(e.code));

/**
 * `/consent?request=<id>`: the person decides whether an MCP client may use the gateway as them.
 * The request id is a secret: it is read once from the address, sent only in request bodies and
 * never put into a query key, so nothing of it stays cached.
 */
export function ConsentPage() {
  const [params] = useSearchParams();
  // Read once: the id stays in the address, not in any cache key.
  const request = useRef(params.get('request') ?? '').current;
  const [failures, setFailures] = useState(0);
  const asked = useRef(false);
  const read = useMutation({
    gcTime: 0, // the view is not kept once the page is left
    networkMode: 'always', // offline it fails, and can be asked for again
    mutationFn: () => api.post('/api/oauth/authorization', { request }, AuthorizationView),
    onError: () => {
      asked.current = false;
      setFailures((n) => n + 1);
    },
  });
  // A request kept for a sign-in by link has served its purpose once the page is shown.
  useEffect(() => {
    takeRequest();
  }, []);
  const { mutate } = read;
  const load = useCallback(() => {
    if (asked.current || request === '') return;
    asked.current = true;
    mutate();
  }, [mutate, request]);
  useEffect(load, [load]);

  if (request === '' || isNotFound(read.error)) {
    return <NotConnected key="closed" title={t.closedTitle} text={t.closed} />;
  }
  if (isForbidden(read.error)) {
    return <NotConnected key="forbidden" title={t.forbiddenTitle} text={t.forbidden} />;
  }
  if (read.data !== undefined) return <Question request={request} view={read.data} />;
  if (failures === 0) return <SoloLoading />;
  // The keys: a card in the place of this one is a new one, and its title takes the focus.
  return (
    <NotConnected
      key="again"
      title={t.errorTitle}
      text={t.notLoaded}
      action={
        <>
          <Button disabled={read.isPending} focusableWhenDisabled onClick={load}>
            <RefreshCwIcon aria-hidden />
            {strings.common.tryAgain}
          </Button>
          {/* The card stays as it is, so another failure has to be said. */}
          <span role="status" className="sr-only">
            {read.isPending ? strings.common.loading : failures > 1 && t.notLoaded}
          </span>
        </>
      }
    />
  );
}

/** The agent, as far as anybody knows it, and the decision about it. */
function Question({ request, view }: { request: string; view: AuthorizationView }) {
  const vouchId = useId();
  const queryClient = useQueryClient();
  const { me, sessionUnknown } = useAuth();
  /** Who was on the card when it opened or a button was pressed. */
  const [asWhom, setAsWhom] = useState(me?.userId);
  const [unchecked, setUnchecked] = useState(false);
  const sent = useRef(false);
  // An answer that was lost may have been taken: from then on the page does not deny it.
  const [unsure, setUnsure] = useState(false);
  const decide = useMutation({
    gcTime: 0,
    networkMode: 'always', // a decision made offline must not be sent later by itself
    mutationFn: async ({ allow, userId }: { allow: boolean; userId: string | undefined }) => {
      const now = await check();
      // Deny lets nobody in, so it goes without the check.
      if (now === undefined && allow) return 'unchecked';
      if (now === null || (now !== undefined && now.userId !== userId)) return 'not-theirs';
      const res = await api.post(
        '/api/oauth/authorization/decision',
        { request, allow },
        DecisionResponse,
      );
      followClientRedirect(res.redirectTo);
      return 'sent';
    },
    onSettled: (outcome, e) => {
      if (outcome !== 'sent') sent.current = false;
      if (isUnsure(e)) setUnsure(true);
    },
  });

  /** Who is signed in now: null for nobody, undefined when there is no telling. */
  async function check() {
    try {
      const now = await recheckSession(queryClient);
      setUnchecked(false);
      return now;
    } catch {
      setUnchecked(true);
      return undefined;
    }
  }
  const look = useEffectEvent(() => {
    if (document.visibilityState === 'visible' && !sent.current) void check();
  });
  useEffect(() => {
    const onChange = () => look();
    document.addEventListener('visibilitychange', onChange);
    return () => document.removeEventListener('visibilitychange', onChange);
  }, []);

  if (decide.isError) {
    if (isNotFound(decide.error)) {
      return <NotConnected title={t.closedTitle} text={t.closed} />;
    }
    if (isForbidden(decide.error)) {
      return (
        <NotConnected title={t.forbiddenTitle} text={unsure ? t.forbiddenUnsure : t.forbidden} />
      );
    }
    // The decision was taken, but the page refuses to go where the answer leads.
    if (!isApiError(decide.error)) {
      return <NotConnected title={t.errorTitle} text={t.errors.unknown} />;
    }
  }

  const busy = decide.isPending || decide.data === 'sent';
  const allowing = busy && decide.variables.allow;
  const denying = busy && !allowing;
  const press = (allow: boolean) => {
    if (sent.current) return;
    sent.current = true;
    setAsWhom(me?.userId);
    decide.mutate({ allow, userId: me?.userId });
  };
  const changed = !busy && me !== null && me.userId !== asWhom;
  const notSent = decide.data === 'unchecked';
  return (
    <SoloPage title={<Title name={view.clientName} />} notice={<p>{t.gets}</p>}>
      <Facts
        facts={[
          [t.you, <You key="you" name={unchecked || sessionUnknown ? undefined : me?.name} />],
          // The site of a described agent is only what its page says, and may be anybody's.
          view.clientHost
            ? [t.describedAt, <Host key="described" host={view.clientHost} />]
            : [t.site, <Site key="site" uri={view.clientUri} />],
          [t.returnsTo, <Host key="returns" host={view.redirectHost} />],
        ]}
      />
      <Vouch id={vouchId} view={view} />
      {changed && (
        <div role="alert">
          <Bar title={t.changedTitle}>{t.changed}</Bar>
        </div>
      )}
      {decide.isError && (
        <ErrorAlert title={unsure ? t.unsureTitle : t.unsentTitle} message={t.unsent} />
      )}
      {notSent && !changed && (
        <ErrorAlert title={unsure ? t.unsureTitle : t.notSentTitle} message={t.notSent} />
      )}
      <SoloActions>
        <Button
          aria-describedby={vouchId}
          disabled={busy}
          focusableWhenDisabled
          onClick={() => press(true)}
        >
          {allowing ? t.allowing : t.allow}
        </Button>
        <Button
          variant="outline"
          disabled={busy}
          focusableWhenDisabled
          onClick={() => press(false)}
        >
          {denying ? t.denying : t.deny}
        </Button>
      </SoloActions>
      {/* On the card from the start: a region that comes with its text may not be read out. */}
      <p role="status" className="sr-only">
        {allowing && t.allowing}
        {denying && t.denying}
      </p>
    </SoloPage>
  );
}

/** The name is whatever the agent calls itself, so it is set apart from the gateway's own words. */
function Title({ name }: { name: string }) {
  return (
    <>
      <bdi className="font-semibold">
        <VisibleText text={name} />
      </bdi>
      {t.consentTitle('')}
    </>
  );
}

/** Who the agent will act as. */
function You({ name }: { name: string | undefined }) {
  if (name === undefined) return <span className="text-muted-foreground">{t.youUnknown}</span>;
  return (
    <b className="font-semibold">
      <VisibleText text={name} />
    </b>
  );
}

function Host({ host }: { host: string }) {
  return (
    <code className="font-mono">
      <VisibleText text={shownHost(host)} />
    </code>
  );
}

/** The site is a link only when it is https; the server refuses others, this keeps the defence. */
function Site({ uri }: { uri: string | null }) {
  if (!uri) return <span className="text-muted-foreground">{t.noSite}</span>;
  if (!uri.startsWith('https://')) return <VisibleText text={shownAddress(uri)} />;
  return (
    <a
      href={uri}
      target="_blank"
      rel="noopener noreferrer"
      className="text-brand-text underline underline-offset-4"
    >
      <VisibleText text={shownAddress(uri)} />
    </a>
  );
}

/** Who stands behind the name: nobody, or the host of the page that describes the agent. */
function Vouch({ id, view }: { id: string; view: AuthorizationView }) {
  if (!view.clientHost) {
    return (
      <div id={id} role="note">
        <Bar title={t.unverifiedTitle}>{view.clientUri ? t.unverified : t.unverifiedNoSite}</Bar>
      </div>
    );
  }
  if (view.loopbackRedirect !== false) {
    return (
      <div id={id} role="note">
        <Bar title={t.loopbackTitle}>
          {/* Without the field nothing is said about where it returns. */}
          {view.loopbackRedirect ? t.loopback : t.nameFrom} <Host host={view.clientHost} />.{' '}
          {t.loopbackAdvice}
        </Bar>
      </div>
    );
  }
  return (
    <p id={id} className="text-[0.8125rem] text-muted-foreground">
      {t.nameFrom} <Host host={view.clientHost} />.
    </p>
  );
}
