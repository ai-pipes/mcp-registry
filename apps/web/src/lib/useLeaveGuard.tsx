import { useEffect, useRef, type MutableRefObject, type ReactNode } from 'react';
import { useBlocker } from 'react-router';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { useUnsavedChanges } from '@/lib/unsavedChanges.ts';
import { strings } from '@/strings.ts';

export interface LeaveGuardOptions {
  /** True while the page holds unsaved changes. */
  dirty: boolean;
  /** Set once the edit is saved or abandoned: leaving no longer needs a confirmation. */
  doneRef: MutableRefObject<boolean>;
  /** Runs when the visitor confirms leaving. */
  onLeave?: () => void;
  /** Of the question, where the usual words do not say what is lost. */
  title?: string;
  description?: string;
  /** Where the focus goes when the visitor stays; by default back to what had it. */
  finalFocus?: () => HTMLElement | boolean;
}

/**
 * Unsaved-changes guard of an editor page: the browser's unload prompt, the shell's "Sign out"
 * check, and a confirmation for route changes (a change of search or hash only is let through).
 * Returns the confirmation dialog to render. A signed-out visitor sees the login page in place,
 * which is no route change, so nothing here has to let a 401 through.
 */
export function useLeaveGuard({
  dirty,
  doneRef,
  onLeave,
  title = strings.editor.leaveTitle,
  description = strings.editor.leaveDescription,
  finalFocus,
}: LeaveGuardOptions): ReactNode {
  // Read outside render (the blocker): updated after every commit.
  const dirtyRef = useRef(dirty);
  useEffect(() => {
    dirtyRef.current = dirty;
  });

  useEffect(() => {
    if (!dirty) return undefined;
    const onBeforeUnload = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [dirty]);

  // Lets the shell's "Sign out" ask first too (it is not a route change of this page).
  useUnsavedChanges(dirty);

  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      dirtyRef.current && !doneRef.current && nextLocation.pathname !== currentLocation.pathname,
  );
  const leaveRef = useRef(false);
  const t = strings.editor;

  return (
    <ConfirmDialog
      open={blocker.state === 'blocked'}
      onOpenChange={(open) => {
        if (open || blocker.state !== 'blocked') return;
        if (leaveRef.current) blocker.proceed();
        else blocker.reset();
        leaveRef.current = false;
      }}
      title={title}
      description={description}
      confirmLabel={t.leaveConfirm}
      destructive
      finalFocus={finalFocus}
      onConfirm={() => {
        doneRef.current = true;
        leaveRef.current = true;
        onLeave?.();
      }}
    />
  );
}
