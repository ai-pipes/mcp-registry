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

/**
 * Whether a query's failure takes the place of a page a person types into. Not while the page has
 * its data: a refetch in the background may fail, and closing the form would lose the text. A 403
 * or 404 does, cached data or not: what a person may no longer see must not stay open.
 */
export function closesPage(query: { isError: boolean; error: unknown; data: unknown }): boolean {
  if (!query.isError) return false;
  const { error } = query;
  return query.data === undefined || (isApiError(error) && [403, 404].includes(error.status));
}

/** The app's QueryClient. */
export function createQueryClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: shouldRetry } } });
}
