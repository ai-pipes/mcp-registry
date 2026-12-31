import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type MutableRefObject,
  type ReactNode,
} from 'react';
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
  /** The edit is saved: its draft is removed, not one stored since, and leaving no longer asks. */
  finish: () => void;
  /**
   * The edit is given up: the draft is removed, and neither a timer nor the unmount brings it back.
   * The editor has to go after it; another one starts from another text.
   */
  drop: () => void;
  /** The leave confirmation to render. */
  leaveDialog: ReactNode;
}

/**
 * The draft side of an editor page: the draft follows every change (debounced) and is flushed on
 * unmount, e.g. when a 401 shows the sign-in page in place of the editor; leaving with unsaved
 * changes asks first and confirming removes the draft.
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
  // What this editor has put into the storage last.
  const storedRef = useRef<Draft>(undefined);
  const write = useCallback(
    (d: Draft) => {
      storedRef.current = d;
      return saveDraft(key, d);
    },
    [key],
  );

  useEffect(() => {
    if (!dirty) return undefined;
    const timer = setTimeout(() => {
      // Saved or abandoned meanwhile: a write now would bring the removed draft back.
      if (!doneRef.current) setDraftKept(write(draftRef.current));
    }, DRAFT_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [dirty, write, revision]);
  useEffect(
    () => () => {
      if (dirtyRef.current && !doneRef.current) write(draftRef.current);
    },
    [write],
  );

  const drop = () => {
    doneRef.current = true;
    clearDraft(key);
  };
  const leaveDialog = useLeaveGuard({
    dirty,
    doneRef,
    onLeave: drop,
    ...strings.editor.leaveUnsent,
  });

  return {
    dirty,
    draftKept,
    doneRef,
    latest: () => draftRef.current,
    changed: () => {
      setDirty(true);
      setRevision((r) => r + 1);
    },
    store: (d) => setDraftKept(write(d)),
    finish: () => {
      // After the person has left, another edit may have stored its own.
      if (!doneRef.current && storedRef.current) clearDraft(key, storedRef.current);
      doneRef.current = true;
      setDirty(false);
    },
    drop,
    leaveDialog,
  };
}
