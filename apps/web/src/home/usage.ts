import type { UsageResponse } from '@mcp/contracts';
import { totals } from '../components/calls/bar.ts';
import type { Service } from '../tools/services.ts';

const NAMED = 5;

/**
 * The services the person's agents called most, and the calls of all others. Only a service the
 * person sees is named: the log also has names an agent made up and services that are hidden.
 */
export function mostUsed(
  usage: UsageResponse,
  services: Service[],
): { top: { service: Service; calls: number }[]; others: number } {
  const seen = new Map(services.map((s) => [s.slug, s]));
  const top = usage.servers
    .flatMap(({ server, calls }) => {
      const service = seen.get(server);
      return service ? [{ service, calls }] : [];
    })
    .toSorted((a, b) => b.calls - a.calls)
    .slice(0, NAMED);
  return { top, others: totals(usage).calls - top.reduce((sum, { calls }) => sum + calls, 0) };
}
