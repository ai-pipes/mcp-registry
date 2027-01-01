import type { ServerView } from '@mcp/contracts';
import { useState } from 'react';

/** A part of a server that is edited and saved apart from the others. */
export interface PartOf<V> {
  read: (server: ServerView) => V;
  same: (a: V, b: V) => boolean;
}

/** Whether `a` is a later answer than `b`. An older replica tells no version: then nobody knows. */
export const isNewer = (a: ServerView | undefined, b: ServerView) =>
  a?.version !== undefined && b.version !== undefined && a.version > b.version;

interface Edit<V> {
  value: V;
  /** The server that `value` is saved over. */
  base: ServerView;
  /** The latest answer: another than `base` only while somebody else's change waits for an answer. */
  seen: ServerView;
  /** What was sent from here and may be stored: when it comes, it is no change of somebody else. */
  sent: { value: V } | undefined;
  /** `seen` counts as a change although its part is the same. */
  contested: boolean;
}

const waits = <V>({ base, seen, contested }: Edit<V>) => contested || seen !== base;

/** `edit` after an answer of the server; null when nothing of it is left to save. */
function settle<V>(
  edit: Edit<V> | null,
  server: ServerView,
  { read, same }: PartOf<V>,
): Edit<V> | null {
  if (!edit || edit.seen === server) return edit;
  const { value, base, sent } = edit;
  const now = read(server);
  if (edit.contested) return same(value, now) ? null : { ...edit, seen: server };
  // The version also moves with the other parts, the secret and the status.
  if (same(now, read(base))) return { ...edit, base: server, seen: server };
  if (same(value, now)) return null;
  if (sent && same(now, sent.value)) {
    return { ...edit, base: server, seen: server, sent: undefined };
  }
  if (same(value, read(base))) return null;
  return { ...edit, seen: server };
}

/**
 * The edit of one part of a server over the version it was begun from. A new answer shows at once
 * while nothing is changed. Later it moves the edit to its version, unless the part itself is another
 * one: then it is `changed`, and the person chooses between `overwrite` and `undo`.
 */
export function useServerPart<V>(server: ServerView, part: PartOf<V>) {
  const [stored, setEdit] = useState<Edit<V> | null>(null);
  const edit = settle(stored, server, part);
  if (edit !== stored) setEdit(edit);

  const base = edit?.base ?? server;
  const changed = edit && waits(edit) ? edit.seen : null;
  const patch = (change: (before: Edit<V>) => Partial<Edit<V>>) =>
    setEdit((before) => before && { ...before, ...change(before) });
  return {
    value: edit ? edit.value : part.read(server),
    set: (value: V) =>
      setEdit((before) =>
        before
          ? { ...before, value }
          : { value, base: server, seen: server, sent: undefined, contested: false },
      ),
    dirty: edit !== null && (changed !== null || !part.same(edit.value, part.read(base))),
    undo: () => setEdit(null),
    /** Its version goes with what is saved. */
    base,
    /** The server as somebody else has changed it meanwhile. */
    changed,
    /** What is here goes over `changed`. */
    overwrite: () => patch(({ seen }) => ({ base: seen, contested: false })),
    /** `value` is on its way to the server; undefined: the last one was refused. */
    sending: (value: V | undefined) =>
      patch(() => ({ sent: value === undefined ? undefined : { value } })),
    /** `answer` has what was sent. It may come after a newer one, which was taken for a conflict. */
    stored: (answer: ServerView) =>
      setEdit((before) =>
        before && isNewer(before.seen, answer)
          ? settle(
              { ...before, base: answer, seen: answer, sent: undefined, contested: false },
              before.seen,
              part,
            )
          : before,
      ),
    /** The server refuses the version although the part is the same: the person decides. */
    contest: () => patch(() => ({ contested: true })),
  };
}
