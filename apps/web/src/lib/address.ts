import { startTransition, use, useLayoutEffect, useOptimistic, useRef } from 'react';
import { UNSAFE_DataRouterContext, useLocation, useNavigate } from 'react-router';

export interface Address {
  /** The query of the address, with our own changes at once. */
  params: URLSearchParams;
  change: (
    edit: (params: URLSearchParams) => void,
    options: { replace: boolean; preventScrollReset: boolean },
  ) => void;
}

/** The query of the address as the state of a page. */
export function useAddress(): Address {
  const location = useLocation();
  const navigate = useNavigate();
  // The only way to the router's own location, which is ahead of the rendered one.
  const router = use(UNSAFE_DataRouterContext)?.router;
  // The router applies a change in a transition, too late for a controlled field: it would lose
  // letters and move the caret. So our own changes show at once, until the address has caught up;
  // everything else (Back, a link) comes from the address.
  const [search, setSearch] = useOptimistic(location.search);
  // Several changes may come before the next render: each one builds on the one before it.
  const latest = useRef(search);
  useLayoutEffect(() => {
    latest.current = search;
  });

  return {
    params: new URLSearchParams(search),
    change: (edit, options) => {
      // Another page is on its way: the change would land in its address. The router's own pathname
      // has the `basename`, `useLocation` does not: with one set, this would stop every change.
      if (router && router.state.location.pathname !== location.pathname) return;
      const params = new URLSearchParams(latest.current);
      const before = params.toString();
      edit(params);
      const after = params.toString();
      if (after === before) return;
      latest.current = after === '' ? '' : `?${after}`;
      startTransition(() => {
        setSearch(latest.current);
        void navigate({ search: after }, options);
      });
    },
  };
}

/** An empty value is not written. */
export function put(params: URLSearchParams, name: string, value: string): void {
  if (value === '') params.delete(name);
  else params.set(name, value);
}
