import { hashKey, useQuery, type QueryKey } from '@tanstack/react-query';
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { closesPage } from '@/api/queryClient.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';

/** The records on a page. One more is asked for: it tells that there are older ones. */
export const LOG_PAGE = 50;

/** The way to a page: the last record of every page before it. The first page has none. */
type Way<T> = readonly T[];

interface Shown<T> {
  way: Way<T>;
  answer: T[];
  updatedAt: number;
}

interface State<T> {
  /** The filters. */
  log: string;
  /** The page asked for. */
  way: Way<T>;
  /** The page on the screen: another one while the page asked for loads, or when it failed. */
  shown: Shown<T> | undefined;
}

export interface LogPages<T> {
  /** Of `rows`, from 1. */
  page: number;
  rows: T[] | undefined;
  hasOlder: boolean;
  older: () => void;
  newer: () => void;
  /** Its data is `rows`; its failure and "Try again" are of the page asked for. */
  loaded: Loaded<T[]>;
  /** Another page is on its way; `rows` are still those of `page`. */
  moving: boolean;
  /** Another page could not be loaded; `rows` are still those of `page`. */
  stuck: boolean;
}

/**
 * The pages of a log, newest first, one after another by a cursor: the server gives no total. Other
 * filters (`queryKey`) begin at the first page. Only that page keeps up with the log. The others stand
 * still while they are read, but a record may still come into them (a call is written when it ends, in
 * the place of its start), so they are asked for again when one comes back.
 */
export function useLogPages<T>({
  queryKey,
  fetchPage,
}: {
  /** With the filters. */
  queryKey: QueryKey;
  /** `cursor` is the last record of the page before, undefined for the first page. */
  fetchPage: (cursor: T | undefined, limit: number) => Promise<T[]>;
}): LogPages<T> {
  const log = hashKey(queryKey);
  const [state, setState] = useState<State<T>>({ log, way: [], shown: undefined });
  const { way, shown: before }: State<T> =
    state.log === log ? state : { log, way: [], shown: undefined };

  const cursor = way.at(-1);
  const key = [...queryKey, cursor ?? null];
  const query = useQuery({
    queryKey: key,
    queryFn: () => fetchPage(cursor, LOG_PAGE + 1),
    // Nor may a page that failed come later, by itself, in place of the one being read.
    ...(cursor !== undefined && {
      staleTime: Infinity,
      gcTime: 0,
      refetchOnWindowFocus: false,
      refetchOnReconnect: false,
    }),
  });
  const asked = useLoaded(query, hashKey(key));

  const { data: answer, failure, updatedAt } = asked;
  const same = before?.way === way && before.answer === answer && before.updatedAt === updatedAt;
  const shown = answer === undefined || same ? before : { way, answer, updatedAt };
  if (state.log !== log || state.shown !== shown) setState({ log, way, shown });

  // What a person may no longer see goes, also when another page tells it.
  const closed = failure !== null && closesPage({ isError: true, error: failure, data: shown });
  const all = closed ? undefined : shown?.answer;
  const rows = useMemo(() => all?.slice(0, LOG_PAGE), [all]);
  const hasOlder = all !== undefined && all.length > LOG_PAGE;
  const away = rows !== undefined && shown?.way !== way;
  const moving = away && (failure === null || asked.retry.retrying);

  const page = (shown?.way.length ?? 0) + 1;
  // As the pages of the other lists: a turned page begins at the top, other filters stay in view.
  const turned = useRef({ log, page });
  useLayoutEffect(() => {
    const last = turned.current;
    turned.current = { log, page };
    if (last.log === log && last.page !== page) window.scrollTo(0, 0);
  }, [log, page]);

  /** A page that failed is asked for again by the same button. */
  const go = (to: Way<T>) => {
    if (!away || to.length !== way.length) setState({ log, way: to, shown });
    else if (!moving) asked.retry.onRetry();
  };

  return {
    page,
    rows,
    hasOlder,
    older: () => {
      const last = rows?.at(-1);
      if (shown && hasOlder && last !== undefined && !moving) go([...shown.way, last]);
    },
    newer: () => {
      if (shown && shown.way.length > 0) go(shown.way.slice(0, -1));
    },
    loaded: {
      ...asked,
      data: rows,
      known: asked.known !== undefined || (away && failure === null) ? rows : undefined,
      updatedAt: shown?.updatedAt ?? 0,
      loading: asked.loading && !away,
      retrying: asked.retrying && !away,
    },
    moving,
    stuck: away && failure !== null,
  };
}
