import { useEffect, useRef } from 'react';

/**
 * Whether the component is still on the page, for work that waits for something first: who has left
 * meanwhile no longer sees what they agreed to, and could not stop it.
 */
export function useStillHere(): () => boolean {
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);
  return () => here.current;
}
