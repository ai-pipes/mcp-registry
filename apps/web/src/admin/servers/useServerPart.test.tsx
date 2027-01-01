import type { ServerView } from '@mcp/contracts';
import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vite-plus/test';
import { serverView } from '../../../test/fixtures.ts';
import { useServerPart } from './useServerPart.ts';

const NAME = {
  read: (server: ServerView) => server.name,
  same: (a: string, b: string) => a.trim() === b.trim(),
};
const view = (name: string, version?: number, over: Partial<ServerView> = {}) =>
  serverView({ name, ...(version !== undefined && { version }), ...over });

function open(first: ServerView) {
  const { result, rerender } = renderHook(
    ({ server }: { server: ServerView }) => useServerPart(server, NAME),
    { initialProps: { server: first } },
  );
  const now = () => {
    const { value, dirty, base, changed } = result.current;
    return { value, dirty, from: base.version, changed: changed?.name ?? null };
  };
  return {
    now,
    answer: (server: ServerView) => rerender({ server }),
    set: (next: string) => act(() => result.current.set(next)),
    undo: () => act(() => result.current.undo()),
    overwrite: () => act(() => result.current.overwrite()),
    sending: (value: string | undefined) => act(() => result.current.sending(value)),
    contest: () => act(() => result.current.contest()),
    stored: (server: ServerView) => act(() => result.current.stored(server)),
  };
}

describe('useServerPart', () => {
  it('shows each new answer while nothing is changed', () => {
    const part = open(view('a', 0));
    expect(part.now()).toEqual({ value: 'a', dirty: false, from: 0, changed: null });
    part.answer(view('b', 1));
    expect(part.now()).toEqual({ value: 'b', dirty: false, from: 1, changed: null });
  });

  it('goes on over a newer version whose part is the same, from version 0 too', () => {
    const part = open(view('a', 0));
    part.set('mine');
    expect(part.now()).toEqual({ value: 'mine', dirty: true, from: 0, changed: null });
    part.answer(view('a', 1, { status: 'disabled' }));
    expect(part.now()).toEqual({ value: 'mine', dirty: true, from: 1, changed: null });
  });

  it('tells of a part that somebody else changed, and keeps what is typed and the version', () => {
    const part = open(view('a', 0));
    part.set('mine');
    part.answer(view('theirs', 1));
    expect(part.now()).toEqual({ value: 'mine', dirty: true, from: 0, changed: 'theirs' });
    part.answer(view('theirs', 2, { status: 'disabled' }));
    expect(part.now()).toMatchObject({ value: 'mine', from: 0, changed: 'theirs' });
  });

  it('tells the changes apart by the part alone when the answers have no version', () => {
    const part = open(view('a'));
    part.set('mine');
    part.answer(view('a', undefined, { status: 'disabled' }));
    expect(part.now()).toMatchObject({ value: 'mine', dirty: true, changed: null });
    part.answer(view('theirs'));
    expect(part.now()).toMatchObject({ value: 'mine', from: undefined, changed: 'theirs' });
  });

  it('"overwrite" goes on from the change of the other', () => {
    const part = open(view('a', 0));
    part.set('mine');
    part.answer(view('theirs', 1));
    part.overwrite();
    expect(part.now()).toEqual({ value: 'mine', dirty: true, from: 1, changed: null });
  });

  it('"undo" takes the latest answer', () => {
    const part = open(view('a', 0));
    part.set('mine');
    part.answer(view('theirs', 1));
    part.undo();
    expect(part.now()).toEqual({ value: 'theirs', dirty: false, from: 1, changed: null });
  });

  it('is unchanged when the same is typed again, and when the server has got the same', () => {
    const part = open(view('a', 0));
    part.set('b');
    part.set('a');
    expect(part.now().dirty).toBe(false);
    part.answer(view('c', 1));
    expect(part.now()).toMatchObject({ value: 'c', dirty: false });
    part.set('d ');
    part.answer(view('d', 2));
    expect(part.now()).toEqual({ value: 'd', dirty: false, from: 2, changed: null });
  });

  it('keeps what is typed over the change of another, also when it is the old value', () => {
    const part = open(view('a', 0));
    part.set('mine');
    part.answer(view('theirs', 1));
    part.set('a');
    expect(part.now()).toEqual({ value: 'a', dirty: true, from: 0, changed: 'theirs' });
  });

  it('a late answer about what was saved leaves nothing to choose, unless more was typed', () => {
    const part = open(view('a', 0));
    part.set('sent');
    part.sending('sent');
    part.answer(view('theirs', 2));
    expect(part.now()).toMatchObject({ value: 'sent', changed: 'theirs' });
    part.stored(view('sent', 1));
    expect(part.now()).toEqual({ value: 'theirs', dirty: false, from: 2, changed: null });

    part.set('sent');
    part.sending('sent');
    part.set('sent and more');
    part.answer(view('a', 4));
    part.stored(view('sent', 3));
    expect(part.now()).toEqual({ value: 'sent and more', dirty: true, from: 3, changed: 'a' });
  });

  it('an answer about what was saved counts also when a newer one takes its place unseen', () => {
    const part = open(view('a', 0));
    part.set('sent');
    part.sending('sent');
    part.stored(view('sent', 1));
    part.answer(view('theirs', 2));
    expect(part.now()).toEqual({ value: 'theirs', dirty: false, from: 2, changed: null });
  });

  it('what was sent from here is nobody else’s change, whatever is typed since', () => {
    const part = open(view('a', 0));
    part.set('sent');
    part.sending('sent');
    part.set('sent and more');
    part.answer(view('sent', 1));
    expect(part.now()).toEqual({ value: 'sent and more', dirty: true, from: 1, changed: null });
    part.answer(view('a', 2));
    expect(part.now()).toMatchObject({ from: 1, changed: 'a' });
  });

  it('the old value typed again after the sending is a change of what was sent', () => {
    const part = open(view('a', 0));
    part.set('sent');
    part.sending('sent');
    part.set('a');
    part.answer(view('sent', 1));
    expect(part.now()).toEqual({ value: 'a', dirty: true, from: 1, changed: null });
  });

  it('what was sent and refused is, when it comes, a change of somebody else', () => {
    const part = open(view('a', 0));
    part.set('sent');
    part.sending('sent');
    part.sending(undefined);
    part.set('mine');
    part.answer(view('sent', 1));
    expect(part.now()).toMatchObject({ value: 'mine', from: 0, changed: 'sent' });
  });

  it('a refusal can be told as a change although the part is the same', () => {
    const part = open(view('a', 0));
    part.set('mine');
    part.contest();
    part.answer(view('a', 1));
    expect(part.now()).toEqual({ value: 'mine', dirty: true, from: 0, changed: 'a' });
    part.overwrite();
    expect(part.now()).toEqual({ value: 'mine', dirty: true, from: 1, changed: null });
  });
});
