import { useQueryClient, type QueryKey } from '@tanstack/react-query';
import { useEffect } from 'react';
import type { Loaded } from '@/lib/useLoaded.ts';

/**
 * Whether what an answer names and `list` does not have is gone. It may as well be new when the list
 * is older than the answer, so the list is then asked for again; until it comes nothing is said.
 */
export function useGone(
  list: Loaded<unknown>,
  {
    queryKey,
    answeredAt,
    missing,
  }: {
    /** Of the list. */
    queryKey: QueryKey;
    /** When the answer came. */
    answeredAt: number;
    /** The answer names something that the list does not have. */
    missing: boolean;
  },
): boolean {
  const client = useQueryClient();
  const older = list.updatedAt < answeredAt;
  const ask = missing && older && list.known !== undefined;
  useEffect(() => {
    // Two parts of the page may ask for the same list.
    if (ask) void client.refetchQueries({ queryKey, exact: true }, { cancelRefetch: false });
  }, [ask, client, queryKey]);
  return list.known !== undefined && !older && !list.retry.retrying;
}
