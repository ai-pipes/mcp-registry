import { useState } from 'react';
import { useLocation } from 'react-router';

/**
 * The state of something open over the page, which any move to another entry of the history closes,
 * "back" included. The setter never changes, so an answer that comes later may use it.
 */
export function useOpenHere() {
  const { key } = useLocation();
  const [open, setOpen] = useState(false);
  const [entry, setEntry] = useState(key);
  if (key !== entry) {
    setEntry(key);
    setOpen(false);
  }
  return [open, setOpen] as const;
}
