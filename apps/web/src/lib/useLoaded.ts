import type { UseQueryResult } from '@tanstack/react-query';
import { useState } from 'react';
import { closesPage, showsError } from '@/api/queryClient.ts';

/** What a page has of one of its requests. */
export interface Loaded<T> {
  data: T | undefined;
  /**
   * The data when the last request succeeded. What a page claims rests on this, not on `data`, which
   * may be out of date.
   */
  known: T | undefined;
  /** When the data came, in ms; 0 before any did. */
  updatedAt: number;
  failure: Error | null;
  loading: boolean;
  /** Still loading, after an attempt that failed. */
  retrying: boolean;
  /** The "Try again" of the request's alert. */
  retry: { onRetry: () => void; retrying: boolean; failures: number };
}

/**
 * What a page with several requests has of one of them. A failure stays from the moment it is shown
 * to the next success: a new attempt would otherwise take the message away, with the focus on its
 * button. With another `subject` it is another request, which has not failed.
 */
export function useLoaded<T>(query: UseQueryResult<T>, subject = ''): Loaded<T> {
  const [last, setLast] = useState<{ failure: Error | null; subject: string }>({
    failure: null,
    subject,
  });
  const before = last.subject === subject ? last.failure : null;
  const failure = showsError(query) ? query.error : query.isSuccess ? null : before;
  if (failure !== last.failure || subject !== last.subject) setLast({ failure, subject });
  const data = closesPage(query) ? undefined : query.data;
  const loading = data === undefined && failure === null;
  return {
    data,
    known: query.isSuccess ? query.data : undefined,
    updatedAt: query.dataUpdatedAt,
    failure,
    loading,
    // An attempt has failed and another one follows: that takes seconds.
    retrying: loading && query.failureCount > 0,
    retry: {
      onRetry: () => void query.refetch(),
      retrying: query.isFetching,
      failures: query.errorUpdateCount,
    },
  };
}

/** Several requests that are one thing to the person. Only those that failed are made again. */
export function together(
  parts: Loaded<unknown>[],
): Pick<Loaded<unknown>, 'failure' | 'loading' | 'retrying' | 'retry'> {
  const failed = parts.filter((part) => part.failure);
  const loading = parts.some((part) => part.loading);
  return {
    failure: failed[0]?.failure ?? null,
    loading,
    retrying: loading && parts.every((part) => !part.loading || part.retrying),
    retry: {
      onRetry: () => {
        for (const part of failed) part.retry.onRetry();
      },
      retrying: failed.some((part) => part.retry.retrying),
      failures: failed.reduce((sum, part) => sum + part.retry.failures, 0),
    },
  };
}
