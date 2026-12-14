import { useEffect, useRef, useState, type MutableRefObject, type ReactNode } from 'react';
import { notify } from '@/lib/notify.ts';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import { strings } from '@/strings.ts';
import { clearDraft, saveDraft, type Draft } from './draft.ts';

const DRAFT_DEBOUNCE_MS = 500;

export interface EditorDraft {
  /** True while the page holds unsaved changes (from the start when a draft was restored). */
  dirty: boolean;
  /** False once the browser refused to store the draft: the editor says so. */
  draftKept: boolean;
  /** Set once the edit is saved or abandoned: leaving no longer asks, no draft is written. */
  doneRef: MutableRefObject<boolean>;
  /** The draft as of the last commit (for code outside render). */
  latest: () => Draft;
  /** Call on every change: marks the page dirty and stores the draft once changes settle. */
  changed: () => void;
  /** Stores `d` now (before a save request: a 401 shows the sign-in page in place). */
  store: (d: Draft) => void;
  /** The edit is saved: the draft is removed and leaving no longer asks. */
  finish: () => void;
  /** The leave confirmation to render. */
  leaveDialog: ReactNode;
}

/**
 * The draft side of an editor page: the draft follows every change (debounced) and is flushed on
 * unmount, e.g. when a 401 shows the sign-in page in place of the editor; a restored draft is
 * announced once; leaving with unsaved changes asks first and confirming removes the draft.
 */
export function useEditorDraft(key: string, draft: Draft, restored: boolean): EditorDraft {
  const [dirty, setDirty] = useState(restored);
  const [revision, setRevision] = useState(0);
  const [draftKept, setDraftKept] = useState(true);

  // Read outside render (timers, the blocker, unmount): updated after every commit.
  const draftRef = useRef(draft);
  const dirtyRef = useRef(dirty);
  useEffect(() => {
    draftRef.current = draft;
    dirtyRef.current = dirty;
  });
  const doneRef = useRef(false);

  // Said once, on open (StrictMode runs effects twice; the ref survives that).
  const toldRef = useRef(false);
  useEffect(() => {
    if (!restored || toldRef.current) return;
    toldRef.current = true;
    notify.success(strings.editor.draftRestored);
  }, [restored]);

  useEffect(() => {
    if (!dirty) return undefined;
    const timer = setTimeout(() => {
      // Saved or abandoned meanwhile: a write now would bring the removed draft back.
      if (!doneRef.current) setDraftKept(saveDraft(key, draftRef.current));
    }, DRAFT_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [dirty, key, revision]);
  useEffect(
    () => () => {
      if (dirtyRef.current && !doneRef.current) saveDraft(key, draftRef.current);
    },
    [key],
  );

  const leaveDialog = useLeaveGuard({ dirty, doneRef, onLeave: () => clearDraft(key) });

  return {
    dirty,
    draftKept,
    doneRef,
    latest: () => draftRef.current,
    changed: () => {
      setDirty(true);
      setRevision((r) => r + 1);
    },
    store: (d) => setDraftKept(saveDraft(key, d)),
    finish: () => {
      doneRef.current = true;
      clearDraft(key);
      setDirty(false);
    },
    leaveDialog,
  };
}
