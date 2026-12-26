import { useQueryClient, type QueryKey } from '@tanstack/react-query';
import { artifactKeys, useFolders, useReviews } from '@/api/artifacts.ts';
import { queryKeys, useConnections } from '@/api/queries.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';

export interface MenuCounts {
  /** Services waiting for the person to connect. */
  tools: number;
  /** Changes waiting for the person's review. */
  reviews: number;
  showReviews: boolean;
}

/**
 * The menu shares each query with the pages, and whoever rendered last sets the options of a shared
 * query. So "the menu does not retry" is decided when a request fails: only while the menu is alone
 * on the query. With a page beside it the app's rule stays. Call `useMenuCounts` once: a second
 * call would count as such a page.
 */
function useRetryWithPage() {
  const client = useQueryClient();
  return (queryKey: QueryKey) =>
    (failureCount: number, error: Error): boolean => {
      const query = client.getQueryCache().find({ queryKey, exact: true });
      if (!query || query.getObserversCount() < 2) return false;
      const usual = client.getDefaultOptions().queries?.retry ?? 3;
      if (typeof usual === 'function') return usual(failureCount, error);
      return usual === true || failureCount < Number(usual);
    };
}

/** The numbers beside the sections and whether Reviews is one of them. A failure shows nothing. */
export function useMenuCounts(): MenuCounts {
  const { me } = useAuth();
  const admin = me?.role === 'admin';
  const retry = useRetryWithPage();
  const connections = useConnections({ retry: retry(queryKeys.connections) });
  // All of them, as most pages ask: one request for both.
  const folders = useFolders('all', {
    enabled: !admin,
    retry: retry(artifactKeys.folderList('all')),
  });
  const showReviews =
    admin || (!folders.isError && (folders.data?.some((f) => f.canReview) ?? false));
  const reviews = useReviews({ enabled: showReviews, retry: retry(artifactKeys.reviews) });
  return {
    tools: connections.isError
      ? 0
      : (connections.data?.filter((c) => c.status !== 'ready').length ?? 0),
    reviews: showReviews && !reviews.isError ? (reviews.data?.length ?? 0) : 0,
    showReviews,
  };
}
