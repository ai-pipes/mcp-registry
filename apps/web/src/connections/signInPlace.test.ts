import { afterEach, beforeEach, expect, it, vi } from 'vite-plus/test';
import { forgetSignInPlace, rememberSignInPlace, signInPlace } from './signInPlace.ts';

beforeEach(() => sessionStorage.clear());
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it('is one of two words, until it is forgotten or another sign-in begins elsewhere', () => {
  expect(signInPlace()).toBeNull();
  rememberSignInPlace('guide');
  expect(signInPlace()).toBe('guide');
  expect(signInPlace()).toBe('guide');
  rememberSignInPlace('home');
  expect(signInPlace()).toBe('home');
  rememberSignInPlace(undefined);
  expect(signInPlace()).toBeNull();
  rememberSignInPlace('home');
  forgetSignInPlace();
  expect(signInPlace()).toBeNull();
  expect(sessionStorage).toHaveLength(0);
});

it('is not believed for long', () => {
  vi.useFakeTimers();
  rememberSignInPlace('home');
  vi.advanceTimersByTime(29 * 60_000);
  expect(signInPlace()).toBe('home');
  vi.advanceTimersByTime(2 * 60_000);
  expect(signInPlace()).toBeNull();
});

it.each([
  '',
  'x',
  'null',
  '1',
  '{}',
  '{"place":"https://evil.example","at":1}',
  '{"place":"home"}',
])('anything else in the storage is no place: %j', (stored) => {
  rememberSignInPlace('home');
  const key = sessionStorage.key(0)!;
  sessionStorage.setItem(key, stored.replace('1}', `${Date.now()}}`));
  expect(signInPlace()).toBeNull();
});

it('storage that refuses is no failure', () => {
  vi.spyOn(window, 'sessionStorage', 'get').mockImplementation(() => {
    throw new DOMException('no', 'SecurityError');
  });
  rememberSignInPlace('home');
  rememberSignInPlace(undefined);
  forgetSignInPlace();
  expect(signInPlace()).toBeNull();
});
