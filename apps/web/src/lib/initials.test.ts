import { expect, it } from 'vite-plus/test';
import { initials } from './initials.ts';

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
