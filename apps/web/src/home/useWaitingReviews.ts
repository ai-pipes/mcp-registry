import type { ReviewItem } from '@mcp/contracts';
import { useReviews } from '@/api/artifacts.ts';
import { together, useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { useReviewRight } from '@/reviews/useReviewRight.ts';

/**
 * The reviews that wait for the person, for as long as it is known that they review. The two
 * requests behind them are one thing to the person: they fail and are tried again together.
 */
export function useWaitingReviews(): Loaded<ReviewItem[]> {
  const { admin, folders, mayReview } = useReviewRight();
  const right = useLoaded(folders);
  const reviewer = mayReview && (admin || right.data !== undefined);
  const reviews = useLoaded(useReviews({ enabled: reviewer }));
  const both = together([...(admin ? [] : [right]), ...(reviewer ? [reviews] : [])]);
  return {
    // Not a reviewer: known to be none.
    data: reviewer ? reviews.data : both.loading || right.failure ? undefined : [],
    known: admin || right.known ? (reviewer ? reviews.known : []) : undefined,
    updatedAt: reviews.updatedAt,
    ...both,
  };
}
