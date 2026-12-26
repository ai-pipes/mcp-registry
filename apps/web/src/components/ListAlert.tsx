import { useRef, type RefObject } from 'react';
import { ErrorAlert, type ErrorAlertProps } from '@/components/ErrorAlert.tsx';
import { useHandOverFocus } from '@/lib/focus.ts';

export interface ListAlertProps extends ErrorAlertProps {
  /** The region of the list: takes the focus when the alert goes with it on its button. */
  results: RefObject<HTMLElement | null>;
}

/** Above a list that shows what is known, when a request behind it failed. */
export function ListAlert({ results, ...alert }: ListAlertProps) {
  const root = useRef<HTMLDivElement>(null);
  useHandOverFocus(root, results);
  return (
    <div ref={root}>
      <ErrorAlert {...alert} />
    </div>
  );
}
