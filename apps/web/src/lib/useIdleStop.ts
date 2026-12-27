import { useEffect, useEffectEvent, useState } from 'react';

/** How long a page goes on asking the server while nobody uses it. */
export const IDLE_MINUTES = 10;

/** The person is there. */
const USE = ['pointerdown', 'pointermove', 'keydown', 'touchstart', 'wheel', 'input'];
/** The person is back. No key and no movement: they lead to the button that says so. */
const RETURN = ['click', 'input', 'visibilitychange'];

function listen(types: string[], heard: () => void): () => void {
  // Before the page's own handlers, which may stop the event.
  const options = { capture: true, passive: true };
  for (const type of types) document.addEventListener(type, heard, options);
  return () => {
    for (const type of types) document.removeEventListener(type, heard, options);
  };
}

/**
 * For a page that asks the server again and again while it waits (`active`). Every request counts as
 * the use of the session, so a page left open would keep it alive for ever: `stopped` after
 * `IDLE_MINUTES` without input. `resume`, a click or the return to the tab goes on, and `check` is
 * called to ask at once.
 */
export function useIdleStop(
  active: boolean,
  check: () => void,
): { stopped: boolean; resume: () => void } {
  const [idle, setIdle] = useState(false);
  if (idle && !active) setIdle(false);
  const stopped = active && idle;

  useEffect(() => {
    if (!active || idle) return undefined;
    let timer: ReturnType<typeof setTimeout>;
    const start = () => {
      clearTimeout(timer);
      timer = setTimeout(() => setIdle(true), IDLE_MINUTES * 60_000);
    };
    start();
    const deaf = listen(USE, start);
    return () => {
      clearTimeout(timer);
      deaf();
    };
  }, [active, idle]);

  const resume = () => {
    if (!stopped) return;
    setIdle(false);
    check();
  };
  const back = useEffectEvent(() => {
    if (document.visibilityState === 'visible') resume();
  });
  useEffect(() => (stopped ? listen(RETURN, back) : undefined), [stopped]);

  return { stopped, resume };
}
