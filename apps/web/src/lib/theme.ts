import { useEffect, useSyncExternalStore } from 'react';

export type Theme = 'light' | 'dark';
export type ThemeChoice = 'system' | Theme;

/** Where the browser keeps the choice; it never goes to the server. */
export const THEME_KEY = 'mcp-theme';

const QUERY = '(prefers-color-scheme: dark)';
const listeners = new Set<() => void>();
// The choice made in this tab when storage refused to keep it.
let unsaved: ThemeChoice | null = null;

/** Anything but `light` or `dark`, or storage that cannot be read, means `system`. */
function readChoice(): ThemeChoice {
  if (unsaved !== null) return unsaved;
  try {
    const stored = localStorage.getItem(THEME_KEY);
    return stored === 'light' || stored === 'dark' ? stored : 'system';
  } catch {
    return 'system';
  }
}

function readSystemTheme(): Theme {
  return window.matchMedia(QUERY).matches ? 'dark' : 'light';
}

/** Puts the `dark` class on `<html>` (the theme variables switch on it) as the choice asks. */
export function applyTheme(): void {
  const choice = readChoice();
  const theme = choice === 'system' ? readSystemTheme() : choice;
  document.documentElement.classList.toggle('dark', theme === 'dark');
}

export function setThemeChoice(choice: ThemeChoice): void {
  try {
    if (choice === 'system') localStorage.removeItem(THEME_KEY);
    else localStorage.setItem(THEME_KEY, choice);
    unsaved = null;
  } catch {
    unsaved = choice;
  }
  applyTheme();
  listeners.forEach((listener) => listener());
}

/** Tells about a new system scheme and a choice made in this tab or another one. */
function subscribe(onChange: () => void): () => void {
  const media = window.matchMedia(QUERY);
  // A null key is `localStorage.clear()` in another tab.
  const onStorage = (event: StorageEvent) => {
    if (event.key !== THEME_KEY && event.key !== null) return;
    unsaved = null;
    onChange();
  };
  listeners.add(onChange);
  media.addEventListener('change', onChange);
  window.addEventListener('storage', onStorage);
  return () => {
    listeners.delete(onChange);
    media.removeEventListener('change', onChange);
    window.removeEventListener('storage', onStorage);
  };
}

/** The choice and the theme it gives now; keeps the class on `<html>` in step with it. */
export function useTheme(): { choice: ThemeChoice; theme: Theme } {
  const choice = useSyncExternalStore(subscribe, readChoice);
  const system = useSyncExternalStore(subscribe, readSystemTheme);
  const theme = choice === 'system' ? system : choice;
  useEffect(() => {
    applyTheme();
  }, [theme]);
  return { choice, theme };
}
