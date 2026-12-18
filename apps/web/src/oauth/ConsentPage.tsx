import { AuthorizationView, DecisionResponse } from '@mcp/contracts';
import { useMutation } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { useSearchParams } from 'react-router';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import { followClientRedirect } from '@/lib/navigate.ts';
import { takeRequest } from './pendingRequest.ts';
import { strings } from '@/strings.ts';

const t = strings.oauth;

/** The site is a link only when it is https; the server refuses others, this keeps the defence. */
function SiteLink({ uri }: { uri: string }) {
  if (!uri.startsWith('https://')) return <span>{uri}</span>;
  return (
    <a href={uri} target="_blank" rel="noopener noreferrer" className="underline">
      {uri}
    </a>
  );
}

/**
 * `/consent?request=<id>`: the person decides whether an MCP client may use the gateway as them.
 * The request id is a secret: it is read once from the address, sent only in request bodies and
 * never put into a query key, so nothing of it stays cached.
 */
export function ConsentPage() {
  const [params] = useSearchParams();
  const { me } = useAuth();
  // Read once: the id stays in the address, not in any cache key.
  const request = useRef(params.get('request') ?? '').current;
  const read = useMutation({
    gcTime: 0, // the view is not kept once the page is left
    mutationFn: () => api.post('/api/oauth/authorization', { request }, AuthorizationView),
  });
  const decide = useMutation({
    gcTime: 0,
    mutationFn: async (allow: boolean) => {
      const res = await api.post(
        '/api/oauth/authorization/decision',
        { request, allow },
        DecisionResponse,
      );
      followClientRedirect(res.redirectTo);
    },
  });
  const started = useRef(false);
  // A request kept for a sign-in by link has served its purpose once the page is shown.
  useEffect(() => {
    takeRequest();
  }, []);
  const { mutate: load } = read;
  useEffect(() => {
    if (started.current || request === '') return;
    started.current = true;
    load();
  }, [load, request]);

  const errorOf = (e: unknown) => {
    if (isApiError(e) && e.status === 404) return t.expired;
    if (isApiError(e) && e.status === 403) return t.forbidden;
    return t.errors['unknown'] ?? t.failed;
  };

  let body;
  if (request === '' || (read.isError && isApiError(read.error) && read.error.status === 404)) {
    body = (
      <p role="alert" className="text-sm">
        {t.expired}
      </p>
    );
  } else if (read.isError) {
    body = (
      <p role="alert" className="text-sm">
        {errorOf(read.error)}
      </p>
    );
  } else if (read.data === undefined) {
    body = (
      <div aria-busy="true">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-16 w-full" />
      </div>
    );
  } else {
    const view = read.data;
    const busy = decide.isPending || decide.isSuccess;
    body = (
      <>
        {view.clientUri !== null && (
          <p className="text-sm">
            {t.site}: <SiteLink uri={view.clientUri} />
          </p>
        )}
        <p className="text-sm">
          {view.clientHost != null ? t.clientHost(view.clientHost) : t.unverified}
        </p>
        <p className="text-sm text-muted-foreground">{t.redirectsTo(view.redirectHost)}</p>
        {view.clientHost != null && view.loopbackRedirect === true && (
          <p
            role="note"
            className="rounded-md border border-destructive p-2 text-sm text-destructive"
          >
            {t.loopbackWarning(view.clientHost)}
          </p>
        )}
        <p className="text-sm">{t.scope}</p>
        <p className="text-sm text-muted-foreground">{t.duration}</p>
        {me !== null && <p className="text-sm text-muted-foreground">{t.signedInAs(me.name)}</p>}
        {decide.isError && (
          <p role="alert" className="text-sm">
            {errorOf(decide.error)}
          </p>
        )}
        <div className="flex gap-2">
          <Button disabled={busy} onClick={() => decide.mutate(true)}>
            {t.allow}
          </Button>
          <Button variant="outline" disabled={busy} onClick={() => decide.mutate(false)}>
            {t.deny}
          </Button>
        </div>
      </>
    );
  }

  return (
    <main className="flex min-h-svh items-center justify-center p-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>
            <h1 className="text-xl font-semibold">
              {read.data ? t.consentTitle(read.data.clientName) : t.consentFallbackTitle}
            </h1>
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">{body}</CardContent>
      </Card>
    </main>
  );
}
