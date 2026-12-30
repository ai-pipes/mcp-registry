import { ServerView, type BridgeStatus } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { queryKeys, useBridge } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.servers;

/** Why calls of this server cannot go through the bridge; `null` when nothing is in the way. */
function bridgeObstacle(bridge: BridgeStatus, slug: string): string | null {
  const needs = bridge.needs.filter((n) => n.server === slug);
  if (needs.some((n) => !n.approved)) return t.bridgeCardPending;
  if (!bridge.configured || !bridge.usable) return t.bridgeNotReady;
  return needs.length === 0 ? t.bridgeCardNotListed : null;
}

/** Says what stands between this server and its agent; nothing while the bridge is being read. */
export function BridgeCardBadge({ slug }: { slug: string }) {
  const { data, isError } = useBridge();
  // A failed re-read keeps what was read before.
  const text = data ? bridgeObstacle(data, slug) : isError ? t.bridgeUnreadable : null;
  return text === null ? null : <Badge variant="secondary">{text}</Badge>;
}

/** An address the agent's card names that only an administrator may put into effect. */
export function HeldAddress({ slug, address }: { slug: string; address: string }) {
  const client = useQueryClient();
  async function approve() {
    const path = `/api/servers/${encodeURIComponent(slug)}/agent-address/approve`;
    // The address shown is the one sent: a card that changed meanwhile is not approved by it.
    const saved = await api.post(path, { url: address }, ServerView);
    notify.success(t.approvedAddressToast);
    client.setQueryData(queryKeys.server(slug), saved);
    await Promise.all([
      client.invalidateQueries({ queryKey: queryKeys.servers }),
      client.invalidateQueries({ queryKey: queryKeys.tools(slug) }),
    ]);
  }
  return (
    <section className="flex flex-col gap-2 rounded-md border p-4 text-sm">
      <h2 className="font-medium">{t.heldAddressTitle}</h2>
      <p className="font-mono break-all">
        <VisibleText text={address} />
      </p>
      <p className="text-muted-foreground">{t.heldAddressHint}</p>
      <ConfirmDialog
        trigger={
          <Button variant="outline" className="self-start">
            {t.approveAddress}
          </Button>
        }
        title={t.approveAddressTitle}
        description={<VisibleText text={address} />}
        confirmLabel={t.approveAddress}
        onConfirm={approve}
      />
    </section>
  );
}
