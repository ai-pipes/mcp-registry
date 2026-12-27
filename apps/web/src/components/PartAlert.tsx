import type { RefObject } from 'react';
import { ListAlert } from '@/components/ListAlert.tsx';
import type { Loaded } from '@/lib/useLoaded.ts';

/** What failed in a part of the page; nothing while nothing did. */
export function PartAlert({
  part,
  failed,
  stale,
  heir,
  className,
}: {
  part: Pick<Loaded<unknown>, 'data' | 'failure' | 'retry'>;
  /** The title without data, and with the data of an earlier answer. */
  failed: string;
  stale: string;
  /** The part itself (`tabIndex={-1}`): takes the focus of the button that goes with the message. */
  heir: RefObject<HTMLElement | null>;
  className?: string;
}) {
  if (!part.failure) return null;
  return (
    <ListAlert
      title={part.data === undefined ? failed : stale}
      error={part.failure}
      {...part.retry}
      results={heir}
      {...(className && { className })}
    />
  );
}
