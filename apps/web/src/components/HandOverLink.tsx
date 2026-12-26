import { useRef, type RefObject } from 'react';
import { Link, type LinkProps } from 'react-router';
import { useHandOverFocus } from '@/lib/focus.ts';

/** A link that may go with a refresh of what it leads to. `heir` is as for `HandOverButton`. */
export function HandOverLink({
  heir,
  ...props
}: Omit<LinkProps, 'ref'> & { heir: RefObject<HTMLElement | null> }) {
  const link = useRef<HTMLAnchorElement>(null);
  useHandOverFocus(link, heir);
  return <Link {...props} ref={link} />;
}
