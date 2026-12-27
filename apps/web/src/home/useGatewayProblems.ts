import { together, type Loaded } from '@/lib/useLoaded.ts';
import { useProblems } from '@/overview/useProblems.ts';

/**
 * How many problems the gateway has, for an administrator; Overview shows which. The three requests
 * behind it are one thing here: they fail and are tried again together. A count that may be out of
 * date is none. A member has no problems to look at. While it is not `enabled` nothing is asked for,
 * known or loading.
 */
export function useGatewayProblems({
  admin,
  enabled,
}: {
  admin: boolean;
  enabled: boolean;
}): Omit<Loaded<number>, 'updatedAt'> {
  const asked = admin && enabled;
  const { servers, failing, tokens, known } = useProblems({ enabled: asked });
  const count = admin ? known?.length : 0;
  return { data: count, known: count, ...together(asked ? [servers, failing, tokens] : []) };
}
