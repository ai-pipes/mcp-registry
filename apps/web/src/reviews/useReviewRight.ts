import { useFolders } from '@/api/artifacts.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';

/**
 * Whether the person reviews: an administrator does, anyone else in a folder that says so. `folders`
 * is the request behind the answer, not made for an administrator; an earlier answer of it holds
 * after a failure.
 */
export function useReviewRight() {
  const { me } = useAuth();
  const admin = me?.role === 'admin';
  // All of them, as most pages ask: one request for all.
  const folders = useFolders('all', { enabled: !admin });
  return { admin, folders, mayReview: admin || (folders.data?.some((f) => f.canReview) ?? false) };
}
