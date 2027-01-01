import type { UserSummary } from '@mcp/contracts';
import { PlusIcon } from 'lucide-react';
import { useRef, useState } from 'react';
import { queryKeys, useUserTokens } from '@/api/queries.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Panel, PANEL_ALERT, PANEL_HINT } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { CreateTokenDialog } from '@/tokens/CreateTokenDialog.tsx';
import { TokenList } from '@/tokens/TokenList.tsx';
import { useRevokeUserToken } from './mutations.ts';
import { personState } from './people.ts';

const t = strings.users.tokens;

/**
 * The tokens of a person or a service account: those that work, the others behind a button. A
 * service account that is on also gets new ones here. Another account needs another `key`: a value
 * shown once must not stay on the page of the next one.
 */
export function TokensPanel({
  user,
  known: userKnown,
}: {
  user: UserSummary;
  /** `user` is of the latest answer. */
  known: boolean;
}) {
  const panel = useRef<HTMLElement>(null);
  const tokens = useLoaded(useUserTokens(user.id), user.id);
  const [creating, setCreating] = useState(false);
  const service = user.kind === 'service';
  const issues = service && !user.disabled;
  const revoke = useRevokeUserToken();

  let ownerState;
  if (personState(user) !== 'active') {
    ownerState = userKnown ? (
      <StatusLabel tone="muted">{t.notNow}</StatusLabel>
    ) : (
      <span className="text-muted-foreground">{strings.users.groupsUnknown}</span>
    );
  }

  return (
    <Panel
      ref={panel}
      heir={panel}
      title={t.title}
      action={
        issues && (
          <HandOverButton heir={panel} onClick={() => setCreating(true)}>
            <PlusIcon aria-hidden />
            {strings.tokens.create}
          </HandOverButton>
        )
      }
    >
      {!service && <p className={PANEL_HINT}>{t.browserAgents}</p>}
      <PartAlert
        part={tokens}
        failed={t.failed}
        stale={t.stale}
        heir={panel}
        className={PANEL_ALERT}
      />
      <TokenList
        tokens={tokens}
        listKey={queryKeys.anyUserTokens}
        heir={panel}
        canRenew={issues}
        ownerState={ownerState}
        none={t.none}
        earlierNone={t.earlierNone}
        onRevoke={({ id }) => revoke.mutateAsync(id)}
      />
      {service && (
        <CreateTokenDialog
          open={creating}
          onOpenChange={setCreating}
          path={`/api/users/${encodeURIComponent(user.id)}/tokens`}
          listKey={queryKeys.anyUserTokens}
        />
      )}
    </Panel>
  );
}
