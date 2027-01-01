import { useEffect, useRef, useState, type RefObject } from 'react';

/** What keeps a form from being saved. `n` says which one it is: each is announced anew. */
export function useProblem<P extends object>() {
  const [problem, setProblem] = useState<(P & { n: number }) | null>(null);
  const count = useRef(0);
  return {
    problem,
    tell: (found: P) => {
      count.current += 1;
      setProblem({ ...found, n: count.current });
    },
    /** The same problem, without what has been dealt with. */
    amend: (change: (before: P) => P | null) =>
      setProblem((before) => {
        const after = before && change(before);
        return after && { ...after, n: before.n };
      }),
    clear: () => setProblem(null),
  };
}

/** The first refused field under `form`; of a group of choices the one that is chosen. */
export function firstRefused(form: HTMLElement | null): HTMLElement | null {
  const found = form?.querySelector<HTMLElement>('[aria-invalid="true"]') ?? null;
  return found?.getAttribute('role') === 'radiogroup'
    ? found.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]')
    : found;
}

/**
 * Takes the person to a problem that is new: to the refused field, else to `message`. Not at a return
 * to the tab, which shows an earlier problem again.
 */
export function useShowProblem(
  problem: { n: number; fields?: object | undefined } | null,
  form: RefObject<HTMLElement | null>,
  message?: RefObject<HTMLElement | null>,
) {
  const told = useRef(problem?.n);
  useEffect(() => {
    if (told.current === problem?.n) return;
    told.current = problem?.n;
    if (problem?.fields) firstRefused(form.current)?.focus();
    else if (problem) message?.current?.scrollIntoView?.({ block: 'nearest' });
  }, [problem, form, message]);
}
