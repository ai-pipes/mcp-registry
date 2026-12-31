import { act } from '@testing-library/react';
import { useEffect, useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { renderWithApp } from '../../test/setup.ts';
import { draftKey, loadDraft, saveDraft, unfreezeDrafts, type Draft } from './draft.ts';
import { useEditorDraft, type EditorDraft } from './useEditorDraft.ts';

const KEY = draftKey('skill', 'deploy-docker');
const draft: Draft = {
  user: 'u1',
  slug: 'deploy-docker',
  baseVersion: 1,
  message: 'm',
  files: [{ path: 'SKILL.md', kind: 'text', text: '# x\n', size: 4 }],
  reupload: [],
};

type Out = { current: EditorDraft | null };

function Harness({ restored, out }: { restored: boolean; out: Out }) {
  const d = useEditorDraft(KEY, draft, restored);
  out.current = d;
  return d.leaveDialog;
}

/** Mounted after the first commit, as an editor opens after its data. */
function Later(props: { restored: boolean; out: Out }) {
  const [shown, setShown] = useState(false);
  useEffect(() => setShown(true), []);
  return shown ? <Harness {...props} /> : null;
}

/** Mounts the hook with `draft` and hands its result out. */
function mount(restored = false) {
  const out: Out = { current: null };
  const rendered = renderWithApp(<Later restored={restored} out={out} />);
  return { ...rendered, hook: () => out.current! };
}

beforeEach(() => {
  sessionStorage.clear();
  unfreezeDrafts();
  vi.useFakeTimers({ shouldAdvanceTime: true });
});

afterEach(() => {
  vi.useRealTimers();
});

describe('useEditorDraft', () => {
  it('stores the draft once the changes settle', () => {
    const { hook } = mount();
    act(() => hook().changed());
    expect(loadDraft(KEY, 'u1')).toBeNull();
    act(() => void vi.advanceTimersByTime(500));
    expect(loadDraft(KEY, 'u1')).toEqual(draft);
    expect(hook().dirty).toBe(true);
  });

  it('a debounced write pending when the edit is done writes nothing', () => {
    const { hook } = mount();
    act(() => hook().changed());
    // The leave dialog's "Leave": done, the draft removed, still dirty until the route changes.
    hook().doneRef.current = true;
    act(() => void vi.advanceTimersByTime(500));
    expect(loadDraft(KEY, 'u1')).toBeNull();
  });

  it('finish() removes the stored draft and is no longer dirty', () => {
    const { hook } = mount();
    act(() => hook().store(draft));
    expect(loadDraft(KEY, 'u1')).toEqual(draft);
    act(() => hook().finish());
    expect(loadDraft(KEY, 'u1')).toBeNull();
    expect(hook().dirty).toBe(false);
    act(() => void vi.advanceTimersByTime(500));
    expect(loadDraft(KEY, 'u1')).toBeNull();
  });

  it('finish() of an editor that has gone leaves the draft of the next one', () => {
    const { hook, unmount } = mount();
    act(() => hook().store(draft));
    const gone = hook();
    unmount();
    saveDraft(KEY, { ...draft, message: 'typed since' });
    act(() => gone.finish());
    expect(loadDraft(KEY, 'u1')?.message).toBe('typed since');
  });

  it('finish() of an editor that has gone removes the text that was saved', () => {
    const { hook, unmount } = mount();
    act(() => hook().store(draft));
    const gone = hook();
    unmount();
    expect(loadDraft(KEY, 'u1')).toEqual(draft);
    act(() => gone.finish());
    expect(loadDraft(KEY, 'u1')).toBeNull();
  });

  it('a dirty editor flushes its draft on unmount', () => {
    const { hook, unmount } = mount();
    act(() => hook().changed());
    unmount();
    expect(loadDraft(KEY, 'u1')).toEqual(draft);
  });

  it('a restored draft starts dirty', () => {
    const { hook } = mount(true);
    expect(hook().dirty).toBe(true);
  });

  it('drop() removes the stored draft, and neither the timer nor the unmount brings it back', () => {
    const { hook, unmount } = mount(true);
    act(() => hook().store(draft));
    act(() => hook().changed());
    act(() => hook().drop());
    expect(loadDraft(KEY, 'u1')).toBeNull();
    act(() => void vi.advanceTimersByTime(500));
    unmount();
    expect(loadDraft(KEY, 'u1')).toBeNull();
  });
});
