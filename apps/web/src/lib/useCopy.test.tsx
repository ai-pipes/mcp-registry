import { act, renderHook } from '@testing-library/react';
import { userEvent } from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { withoutClipboard } from '../../test/clipboard.ts';
import { useCopy } from './useCopy.ts';

describe('useCopy', () => {
  // Puts a clipboard into jsdom, which has none.
  beforeEach(() => void userEvent.setup());
  afterEach(() => vi.restoreAllMocks());

  it('puts the value in the clipboard', async () => {
    const onFail = vi.fn<() => void>();
    const { result } = renderHook(() => useCopy('a\u200Bb\n', onFail));
    let copied: boolean | undefined;
    await act(async () => {
      copied = await result.current.copy();
    });
    expect(copied).toBe(true);
    expect(await navigator.clipboard.readText()).toBe('a\u200Bb\n');
    expect(result.current.failed).toBe(false);
    expect(onFail).not.toHaveBeenCalled();
  });

  it('says that it failed where there is no clipboard, until a copy succeeds', async () => {
    const onFail = vi.fn<() => void>();
    const { result } = renderHook(() => useCopy('text', onFail));
    const missing = withoutClipboard();
    let copied: boolean | undefined;
    await act(async () => {
      copied = await result.current.copy();
    });
    expect(copied).toBe(false);
    expect(result.current.failed).toBe(true);
    expect(onFail).toHaveBeenCalledTimes(1);

    missing.mockRestore();
    await act(async () => {
      copied = await result.current.copy();
    });
    expect(copied).toBe(true);
    expect(result.current.failed).toBe(false);
    expect(onFail).toHaveBeenCalledTimes(1);
  });

  it('says that it failed when the browser refuses', async () => {
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('no'));
    const { result } = renderHook(() => useCopy('text'));
    await act(async () => {
      expect(await result.current.copy()).toBe(false);
    });
    expect(result.current.failed).toBe(true);
  });
});
