import { afterEach, expect, it, vi } from 'vite-plus/test';
import { initials } from './initials.ts';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

it.each([
  ['Maria Petrova', 'MP'],
  ['admin', 'A'],
  ['Анна', 'А'],
  ['  ', '?'],
  ['', '?'],
  ['  Maria   Petrova ', 'MP'],
  // The first and the last word: a circle has room for two letters.
  ['Ana Maria de Souza', 'AS'],
  // One character for the reader, several code points.
  ['👩‍💻 Dev', '👩‍💻D'],
  ['e\u0301va', 'E\u0301'],
])('%j: %s', (name, expected) => {
  expect(initials(name)).toBe(expected);
});

// The bar is on every page: without this the whole app would stay blank in an older browser.
it('works in a browser without Intl.Segmenter', async () => {
  vi.stubGlobal('Intl', { ...Intl, Segmenter: undefined });
  vi.resetModules();
  const fresh = await import('./initials.ts');
  expect(fresh.initials('Maria Petrova')).toBe('MP');
  // Not half of a surrogate pair.
  expect(fresh.initials('😀 dev')).toBe('😀D');
});
