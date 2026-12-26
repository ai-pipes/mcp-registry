import { useImperativeHandle, useRef, type ComponentProps, type RefObject } from 'react';
import { Button } from '@/components/ui/button';
import { useHandOverFocus } from '@/lib/focus.ts';

export interface HandOverButtonProps extends ComponentProps<typeof Button> {
  /** Takes the focus (`tabIndex={-1}`) when the button goes with it. */
  heir: RefObject<HTMLElement | null>;
}

/** A small button that may go with a refresh of what it acts on. */
export function HandOverButton({ heir, ref, ...props }: HandOverButtonProps) {
  const button = useRef<HTMLButtonElement>(null);
  useHandOverFocus(button, heir);
  // The trigger of a dialog has a ref of its own here.
  useImperativeHandle(ref, () => button.current!, []);
  return <Button size="sm" {...props} ref={button} />;
}
