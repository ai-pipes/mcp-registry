import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { applyTheme, setThemeChoice, THEME_KEY, useTheme } from './theme.ts';

const originalMatchMedia = window.matchMedia;
let systemDark = false;
let media = new EventTarget();

function setSystemDark(dark: boolean) {
  systemDark = dark;
  act(() => {
    media.dispatchEvent(new Event('change'));
  });
}

/** What another tab of the same origin causes here. */
function storageEvent(key: string | null) {
  act(() => {
    window.dispatchEvent(new StorageEvent('storage', { key }));
  });
}

const isDark = () => document.documentElement.classList.contains('dark');

beforeEach(() => {
  systemDark = false;
  media = new EventTarget();
  window.matchMedia = (query: string) =>
    Object.assign(media, {
      matches: systemDark,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
    });
});

afterEach(() => {
  vi.restoreAllMocks();
  setThemeChoice('system'); // also forgets a choice that storage refused to keep
  localStorage.clear();
  document.documentElement.classList.remove('dark');
  window.matchMedia = originalMatchMedia;
});

describe('theme', () => {
  it('follows the system while nothing is stored', () => {
    const { result } = renderHook(useTheme);
    expect(result.current).toEqual({ choice: 'system', theme: 'light' });
    expect(isDark()).toBe(false);

    setSystemDark(true);
    expect(result.current).toEqual({ choice: 'system', theme: 'dark' });
    expect(isDark()).toBe(true);
  });

  it('a stored choice wins over the system and is applied to a fresh <html>', () => {
    setThemeChoice('dark');
    expect(localStorage.getItem(THEME_KEY)).toBe('dark');
    expect(isDark()).toBe(true);

    document.documentElement.classList.remove('dark');
    applyTheme();
    expect(isDark()).toBe(true);
    expect(renderHook(useTheme).result.current).toEqual({ choice: 'dark', theme: 'dark' });
  });

  it('light stays light on a dark system', () => {
    systemDark = true;
    const { result } = renderHook(useTheme);
    act(() => setThemeChoice('light'));
    expect(result.current).toEqual({ choice: 'light', theme: 'light' });
    expect(isDark()).toBe(false);
  });

  it('takes an invalid stored value as system', () => {
    localStorage.setItem(THEME_KEY, 'purple');
    systemDark = true;
    expect(renderHook(useTheme).result.current).toEqual({ choice: 'system', theme: 'dark' });
  });

  it('takes storage that cannot be read as system', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('SecurityError');
    });
    expect(() => applyTheme()).not.toThrow();
    expect(renderHook(useTheme).result.current).toEqual({ choice: 'system', theme: 'light' });
  });

  it('keeps the choice in this tab when storage refuses to write it', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('QuotaExceededError');
    });
    const { result } = renderHook(useTheme);
    act(() => setThemeChoice('dark'));
    expect(result.current).toEqual({ choice: 'dark', theme: 'dark' });
    expect(isDark()).toBe(true);
  });

  it('a choice in another tab replaces one that storage refused to keep', () => {
    const refuse = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('QuotaExceededError');
    });
    const { result } = renderHook(useTheme);
    act(() => setThemeChoice('dark'));
    refuse.mockRestore();

    localStorage.setItem(THEME_KEY, 'light');
    expect(result.current.choice).toBe('dark');
    storageEvent(THEME_KEY);
    expect(result.current).toEqual({ choice: 'light', theme: 'light' });
    expect(isDark()).toBe(false);
  });

  it('picks up a change made in another tab', () => {
    const { result } = renderHook(useTheme);
    localStorage.setItem(THEME_KEY, 'dark');
    storageEvent('another-key');
    expect(result.current.choice).toBe('system');

    storageEvent(THEME_KEY);
    expect(result.current).toEqual({ choice: 'dark', theme: 'dark' });
    expect(isDark()).toBe(true);

    localStorage.clear();
    storageEvent(null);
    expect(result.current).toEqual({ choice: 'system', theme: 'light' });
    expect(isDark()).toBe(false);
  });

  it('system removes the stored entry', () => {
    setThemeChoice('light');
    setThemeChoice('system');
    expect(localStorage.getItem(THEME_KEY)).toBeNull();
  });
});
