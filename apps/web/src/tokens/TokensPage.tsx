import { useMutation, useQueryClient } from '@tanstack/react-query';
import { PlusIcon } from 'lucide-react';
import { useRef, useState } from 'react';
import { api } from '@/api/client.ts';
import { queryKeys, useGrants, useTokens } from '@/api/queries.ts';
import { endSession, useAuth } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD, Panel, PANEL_ALERT, PANEL_HINT } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Button } from '@/components/ui/button';
import { ConnectAgentDialog } from '@/home/ConnectAgentDialog.tsx';
import { notify } from '@/lib/notify.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { BrowserAgents } from './BrowserAgents.tsx';
import { CreateTokenDialog } from './CreateTokenDialog.tsx';
import { ExpiringBar } from './ExpiringBar.tsx';
import { isLive } from './lifetime.ts';
import { useTokenRotation } from './RotateTokenDialog.tsx';
import { TokenList } from './TokenList.tsx';

const t = strings.tokens;
const own = t.own;

function useRevokeToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(`/api/tokens/${encodeURIComponent(id)}`),
    onSuccess: () => {
      notify.success(t.revokedToast);
      return client.invalidateQueries({ queryKey: queryKeys.tokens });
    },
  });
}

function SignOutEverywhere() {
  const client = useQueryClient();
  return (
    <section
      className={cn(CARD, 'flex flex-wrap items-center gap-x-3.5 gap-y-2.5 px-4 py-5 md:px-6')}
    >
      <div className="min-w-0 flex-[1_1_260px]">
        <h2 className="text-[1.0625rem] font-semibold tracking-[-0.02em]">{t.signOutEverywhere}</h2>
        <p className="text-[0.8125rem] text-muted-foreground">{t.signOutEverywhereHint}</p>
      </div>
      <ConfirmDialog
        trigger={<Button variant="outline">{t.signOutEverywhere}</Button>}
        title={t.signOutEverywhereTitle}
        description={t.signOutEverywhereDescription}
        confirmLabel={t.signOutEverywhere}
        destructive
        onConfirm={() => endSession(client, '/api/auth/logout-all')}
      />
    </section>
  );
}

/** `/tokens`: the programs that act for the person, and the end of all their sessions. */
export function TokensPage() {
  const { me } = useAuth();
  // What a person has begun here, such as a new token, is never another person's.
  return me && <MyAgents key={me.userId} />;
}

function MyAgents() {
  const agents = useLoaded(useGrants());
  const tokens = useLoaded(useTokens());
  const now = new Date();
  const page = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLElement>(null);
  const revoke = useRevokeToken();
  // That of the bar; the list has its own.
  const rotation = useTokenRotation(queryKeys.tokens, () => true, page, tokens.known);
  const [connecting, setConnecting] = useState(false);
  const [creating, setCreating] = useState(false);

  return (
    <div
      ref={page}
      role="group"
      aria-label={t.title}
      tabIndex={-1}
      // Not a control: it only takes the focus of what goes from the page.
      className="mx-auto flex w-full max-w-[820px] flex-col gap-7 outline-none"
    >
      <PageHeader
        title={t.title}
        description={own.hint}
        actions={
          <Button onClick={() => setConnecting(true)}>
            <PlusIcon aria-hidden />
            {strings.connectAgent.title}
          </Button>
        }
      />
      <ExpiringBar tokens={tokens.data ?? []} now={now} onRenew={rotation.rotate} heir={page} />
      <BrowserAgents agents={agents} page={page} />
      <Panel
        ref={panel}
        heir={page}
        title={own.tokens}
        action={
          <Button variant="outline" size="sm" onClick={() => setCreating(true)}>
            <PlusIcon aria-hidden />
            {own.create}
          </Button>
        }
      >
        <p className={PANEL_HINT}>
          {own.tokensFor} <code className="font-mono">{own.cli}</code> {own.tokensAct}
        </p>
        <PartAlert
          part={tokens}
          failed={own.failed}
          stale={own.stale}
          heir={panel}
          className={PANEL_ALERT}
        />
        <TokenList
          tokens={tokens}
          listKey={queryKeys.tokens}
          heir={panel}
          canRenew
          none={tokens.data?.length ? own.noneWorks : own.none}
          earlierNone={own.earlierNone}
          question={(token) => own.revokeQuestion(token.name, isLive(token, now))}
          onRevoke={({ id }) => revoke.mutateAsync(id)}
        />
      </Panel>
      <SignOutEverywhere />
      {rotation.dialog}
      <ConnectAgentDialog
        open={connecting}
        onClose={() => setConnecting(false)}
        browser={agents.data === undefined ? undefined : agents.data !== null}
        fallbackFocus={page}
      />
      <CreateTokenDialog
        open={creating}
        onOpenChange={setCreating}
        path="/api/tokens"
        listKey={queryKeys.tokens}
      />
    </div>
  );
}
