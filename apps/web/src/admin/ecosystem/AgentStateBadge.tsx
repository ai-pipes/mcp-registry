import type { UserSummary } from '@mcp/contracts';
import { Badge } from '@/components/ui/badge';
import { strings } from '@/strings.ts';

/** What the agents registry's feed said about an account's agent, when it refuses its tokens. */
export function AgentStateBadge({ state }: { state: UserSummary['ecosystemState'] }) {
  if (state === 'suspended')
    return <Badge variant="destructive">{strings.ecosystem.ecosystemSuspendedBadge}</Badge>;
  if (state === 'retired')
    return <Badge variant="destructive">{strings.ecosystem.ecosystemRetiredBadge}</Badge>;
  return null;
}
