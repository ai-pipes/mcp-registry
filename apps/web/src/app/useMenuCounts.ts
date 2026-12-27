import { useReviews } from '@/api/artifacts.ts';
import { useConnections } from '@/api/queries.ts';
import { useReviewRight } from '@/reviews/useReviewRight.ts';
import { signInExpired } from '@/tools/services.ts';

export interface MenuCounts {
  /** Services whose sign-in has expired. One the person never connected is not counted. */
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
  const connections = useConnections();
  const { mayReview: showReviews } = useReviewRight();
  const reviews = useReviews({ enabled: showReviews });
  return {
    tools: connections.isError
      ? 0
      : (connections.data?.filter(({ status }) => signInExpired(status)).length ?? 0),
    reviews: showReviews && !reviews.isError ? (reviews.data?.length ?? 0) : 0,
    showReviews,
  };
}
