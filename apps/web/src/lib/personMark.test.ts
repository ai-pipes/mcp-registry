import { afterEach, beforeEach, expect, it, vi } from 'vite-plus/test';
import { callsSeen, guideSkipped } from './personMark.ts';

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it('is kept in the browser for each person', () => {
  expect(guideSkipped.has('u1')).toBe(false);
  guideSkipped.set('u1', true);
  expect(guideSkipped.has('u1')).toBe(true);
  expect(guideSkipped.has('u2')).toBe(false);
  expect(callsSeen.has('u1')).toBe(false);
  expect(localStorage).toHaveLength(1);
  guideSkipped.set('u1', false);
  expect(guideSkipped.has('u1')).toBe(false);
  expect(localStorage).toHaveLength(0);
});

const refuse = () => {
  throw new DOMException('no', 'SecurityError');
};

it.each([
  [
    'refuses',
    () => {
      vi.spyOn(Storage.prototype, 'getItem').mockImplementation(refuse);
      vi.spyOn(Storage.prototype, 'setItem').mockImplementation(refuse);
      vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(refuse);
    },
  ],
  ['cannot be reached', () => vi.spyOn(window, 'localStorage', 'get').mockImplementation(refuse)],
  ['is not there', () => vi.stubGlobal('localStorage', undefined)],
])('storage that %s: remembered until the page is loaded again', (_, spoil) => {
  spoil();
  expect(guideSkipped.has('u3')).toBe(false);
  guideSkipped.set('u3', true);
  expect(guideSkipped.has('u3')).toBe(true);
  expect(guideSkipped.has('u4')).toBe(false);
  guideSkipped.set('u3', false);
  expect(guideSkipped.has('u3')).toBe(false);
});
