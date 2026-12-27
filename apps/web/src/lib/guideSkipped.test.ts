import { afterEach, beforeEach, expect, it, vi } from 'vite-plus/test';
import { isGuideSkipped, setGuideSkipped } from './guideSkipped.ts';

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it('is kept in the browser for each person', () => {
  expect(isGuideSkipped('u1')).toBe(false);
  setGuideSkipped('u1', true);
  expect(isGuideSkipped('u1')).toBe(true);
  expect(isGuideSkipped('u2')).toBe(false);
  expect(localStorage).toHaveLength(1);
  setGuideSkipped('u1', false);
  expect(isGuideSkipped('u1')).toBe(false);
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
  expect(isGuideSkipped('u3')).toBe(false);
  setGuideSkipped('u3', true);
  expect(isGuideSkipped('u3')).toBe(true);
  expect(isGuideSkipped('u4')).toBe(false);
  setGuideSkipped('u3', false);
  expect(isGuideSkipped('u3')).toBe(false);
});
