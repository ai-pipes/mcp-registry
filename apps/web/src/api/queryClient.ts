import { QueryClient } from '@tanstack/react-query';
import { isApiError } from './errors.ts';

/** A 4xx answer will not change on retry; network errors and 5xx get up to 3 retries. */
function shouldRetry(failureCount: number, error: unknown): boolean {
  return failureCount < 3 && !(isApiError(error) && error.status >= 400 && error.status < 500);
}

/**
 * Whether a page shows a query's failure. The menu reads some queries too, so one may hold data and
 * the failure of a refetch made while the person was elsewhere: not shown while it is asked again.
 */
export function showsError(query: {
  isError: boolean;
  isFetching: boolean;
  data: unknown;
}): boolean {
  return query.isError && !(query.data !== undefined && query.isFetching);
}

/** The app's QueryClient. */
export function createQueryClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: shouldRetry } } });
}
