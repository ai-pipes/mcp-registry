import type { OAuthGrantSummary } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useRef, useState, type RefObject } from 'react';
import { api } from '@/api/client.ts';
import { queryKeys } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Panel, PANEL_ALERT, PANEL_HINT, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { VisibleText } from '@/components/VisibleText.tsx';
import { When } from '@/components/When.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';

const t = strings.oauth.agents;

function useRevokeAgent() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id }: OAuthGrantSummary) =>
      api.delete(`/api/oauth/grants/${encodeURIComponent(id)}`),
    onSuccess: (_, { clientName }) => {
      notify.success(t.revokedToast(visibleText(clientName)));
      return client.invalidateQueries({ queryKey: queryKeys.grants });
    },
  });
}

/**
 * The agents the person allowed on the consent page. Nothing where the server lets none in that way
 * (`data` is null).
 */
export function BrowserAgents({
  agents,
  page,
}: {
  agents: Loaded<OAuthGrantSummary[] | null>;
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
}) {
  const panel = useRef<HTMLElement>(null);
  const revoke = useRevokeAgent();
  // The dialog is not in the row, which goes before the dialog closes.
  const [revoking, setRevoking] = useState<OAuthGrantSummary | null>(null);
  const [asking, setAsking] = useState(false);
  const finalFocus = useReturnFocus(asking, panel);

  if (agents.data === null) return null;
  return (
    <Panel ref={panel} heir={page} title={t.title}>
      <p className={PANEL_HINT}>{t.hint}</p>
      <PartAlert
        part={agents}
        failed={t.failed}
        stale={t.stale}
        heir={panel}
        className={PANEL_ALERT}
      />
      {agents.loading && <PanelLoading />}
      {agents.data?.length === 0 && (
        <p className="px-4 pb-5 text-muted-foreground md:px-6">
          {agents.known ? t.none : t.earlierNone}
        </p>
      )}
      {agents.data && agents.data.length > 0 && (
        <div className="@container">
          <Table className="@max-[760px]:table-stacked">
            <TableHeader>
              <TableRow>
                <TableHead>{t.name}</TableHead>
                <TableHead>{t.connected}</TableHead>
                <TableHead>{t.lastUsed}</TableHead>
                <TableHead>
                  <span className="sr-only">{t.actions}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {agents.data.map((agent) => (
                <TableRow key={agent.id}>
                  <TableCell className="font-semibold whitespace-normal wrap-anywhere">
                    <VisibleText text={agent.clientName} />
                  </TableCell>
                  <TableCell data-label={t.connected} className="text-muted-foreground">
                    <When iso={agent.startedAt} />
                  </TableCell>
                  <TableCell data-label={t.lastUsed} className="text-muted-foreground">
                    <When iso={agent.lastUsedAt} time />
                  </TableCell>
                  <TableCell>
                    <div className="flex justify-end @max-[760px]:justify-start">
                      <HandOverButton
                        heir={panel}
                        variant="ghost"
                        className="text-destructive"
                        aria-label={visibleText(t.revokeAria(agent.clientName))}
                        onClick={() => {
                          setRevoking(agent);
                          setAsking(true);
                        }}
                      >
                        {t.revoke}
                      </HandOverButton>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      <ConfirmDialog
        trigger={null}
        open={asking}
        onOpenChange={setAsking}
        title={visibleText(t.revokeTitle(revoking?.clientName ?? ''))}
        description={t.revokeDescription}
        confirmLabel={t.revoke}
        destructive
        finalFocus={finalFocus}
        onConfirm={async () => {
          if (revoking) await revoke.mutateAsync(revoking);
        }}
      />
    </Panel>
  );
}
