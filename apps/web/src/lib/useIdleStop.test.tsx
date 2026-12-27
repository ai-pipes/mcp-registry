import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vite-plus/test';
import { IDLE_MINUTES, useIdleStop } from './useIdleStop.ts';

const MINUTE = 60_000;
const IDLE = IDLE_MINUTES * MINUTE;

beforeEach(() => void vi.useFakeTimers());
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const pass = (ms: number) => act(() => void vi.advanceTimersByTime(ms));
const send = (type: string) =>
  act(() => void document.body.dispatchEvent(new Event(type, { bubbles: true })));

function setup(active = true) {
  const check = vi.fn();
  const hook = renderHook((on: boolean) => useIdleStop(on, check), { initialProps: active });
  return { ...hook, check, stopped: () => hook.result.current.stopped };
}

it('stops after ten minutes without input, not before', () => {
  const { stopped, check } = setup();
  expect(IDLE_MINUTES).toBe(10);
  pass(IDLE - 1);
  expect(stopped()).toBe(false);
  pass(1);
  expect(stopped()).toBe(true);
  expect(check).not.toHaveBeenCalled();
});

it.each(['pointerdown', 'pointermove', 'keydown', 'touchstart', 'wheel', 'input'])(
  '%s starts the ten minutes anew',
  (type) => {
    const { stopped, check } = setup();
    pass(IDLE - 1);
    send(type);
    pass(IDLE - 1);
    expect(stopped()).toBe(false);
    expect(check).not.toHaveBeenCalled();
    pass(1);
    expect(stopped()).toBe(true);
  },
);

it('goes on when told to, and asks at once', () => {
  const { stopped, check, result } = setup();
  pass(IDLE);
  act(() => result.current.resume());
  expect(stopped()).toBe(false);
  expect(check).toHaveBeenCalledTimes(1);
  pass(IDLE);
  expect(stopped()).toBe(true);
});

it.each(['click', 'input', 'visibilitychange'])('%s goes on too, once', (type) => {
  const { stopped, check } = setup();
  pass(IDLE);
  send(type);
  expect(stopped()).toBe(false);
  send(type);
  expect(check).toHaveBeenCalledTimes(1);
});

it.each(['pointermove', 'keydown'])(
  '%s does not: the button would go before it is reached',
  (type) => {
    const { stopped } = setup();
    pass(IDLE);
    send(type);
    expect(stopped()).toBe(true);
  },
);

it('a tab that is hidden is no reason to go on', () => {
  const { stopped } = setup();
  pass(IDLE);
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  send('visibilitychange');
  expect(stopped()).toBe(true);
});

it('counts only while something is looked for, and starts anew with the next wait', () => {
  const { stopped, check, rerender } = setup(false);
  pass(2 * IDLE);
  expect(stopped()).toBe(false);
  rerender(true);
  pass(IDLE);
  expect(stopped()).toBe(true);
  rerender(false);
  expect(stopped()).toBe(false);
  rerender(true);
  expect(stopped()).toBe(false);
  expect(check).not.toHaveBeenCalled();
});
