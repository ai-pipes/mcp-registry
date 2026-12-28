import { put, useAddress } from './address.ts';

export const PAGE_SIZE = 20;

export interface ListState<F extends string> {
  /** As typed, for the field. Trim it to filter by it: only spaces are no search (`active`). */
  q: string;
  /** An empty string means any. */
  filters: Record<F, string>;
  /** From 1. It may be past the end: `paginate` answers with the last page then. */
  page: number;
  /** Something is searched or filtered. */
  active: boolean;
  setQ: (v: string) => void;
  /** For a search made with a button, not letter by letter: Back returns to the one before. */
  submitQ: (v: string) => void;
  setFilter: (name: F, v: string) => void;
  setPage: (n: number) => void;
  /** `keep`: a filter that the page does not show now. */
  clear: (keep?: F) => void;
}

// The overload gives the result the names of `allowed`; a loop over them loses the type.
function readFilters<F extends string>(
  allowed: Record<F, readonly string[]>,
  params: URLSearchParams,
): Record<F, string>;
function readFilters(allowed: Record<string, readonly string[]>, params: URLSearchParams) {
  return Object.fromEntries(
    Object.entries(allowed).map(([name, values]) => {
      const value = params.get(name) ?? '';
      return [name, values.includes(value) ? value : ''];
    }),
  );
}

function readPage(params: URLSearchParams): number {
  const page = params.get('page') ?? '';
  return /^[1-9]\d*$/.test(page) ? Number(page) : 1;
}

/**
 * The search, the filters and the page of a list, kept in the address: `q`, the filter's name and
 * `page`. `allowed` has the values of each filter; any other value in the address counts as "any".
 */
export function useListState<F extends string>(
  allowed: Record<F, readonly string[]>,
): ListState<F> {
  const { params, change } = useAddress();
  const q = params.get('q') ?? '';
  const filters = readFilters(allowed, params);
  const search = (v: string, replace: boolean) =>
    change(
      (p) => {
        put(p, 'q', v);
        p.delete('page');
      },
      { replace, preventScrollReset: true },
    );

  return {
    q,
    filters,
    page: readPage(params),
    active: q.trim() !== '' || Object.values(filters).some((v) => v !== ''),
    setQ: (v) => search(v, true),
    submitQ: (v) => search(v, false),
    setFilter: (name, v) =>
      change(
        (p) => {
          put(p, name, v);
          p.delete('page');
        },
        { replace: false, preventScrollReset: true },
      ),
    setPage: (n) =>
      change((p) => put(p, 'page', n > 1 ? String(n) : ''), {
        replace: false,
        preventScrollReset: false,
      }),
    clear: (keep) =>
      change(
        (p) =>
          ['q', 'page', ...Object.keys(allowed)]
            .filter((name) => name !== keep)
            .forEach((name) => p.delete(name)),
        { replace: false, preventScrollReset: true },
      ),
  };
}

export interface Paged<T> {
  rows: T[];
  page: number;
  pages: number;
  /** The first and the last row shown, from 1; both 0 without rows. */
  from: number;
  to: number;
  total: number;
}

/** One page of `rows`; a page past the end is the last one. */
export function paginate<T>(rows: readonly T[], page: number, size = PAGE_SIZE): Paged<T> {
  const total = rows.length;
  const pages = Math.max(1, Math.ceil(total / size));
  const current = Math.min(Math.max(1, page), pages);
  const start = (current - 1) * size;
  const shown = rows.slice(start, start + size);
  return {
    rows: shown,
    page: current,
    pages,
    from: total === 0 ? 0 : start + 1,
    to: start + shown.length,
    total,
  };
}
