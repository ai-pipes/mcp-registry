import { useFolders, useReviews } from '@/api/artifacts.ts';
import { useConnections } from '@/api/queries.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';

export interface MenuCounts {
  /** Services waiting for the person to connect. */
  tools: number;
  /** Changes waiting for the person's review. */
  reviews: number;
  showReviews: boolean;
}

/**
 * The numbers beside the sections and whether Reviews is one of them. A failure shows no number, but
 * leaves the section that an earlier answer gave.
 */
export function useMenuCounts(): MenuCounts {
  const { me } = useAuth();
  const admin = me?.role === 'admin';
  const connections = useConnections();
  // All of them, as most pages ask: one request for both.
  const folders = useFolders('all', { enabled: !admin });
  const showReviews = admin || (folders.data?.some((f) => f.canReview) ?? false);
  const reviews = useReviews({ enabled: showReviews });
  return {
    tools: connections.isError
      ? 0
      : (connections.data?.filter((c) => c.status !== 'ready').length ?? 0),
    reviews: showReviews && !reviews.isError ? (reviews.data?.length ?? 0) : 0,
    showReviews,
  };
}
