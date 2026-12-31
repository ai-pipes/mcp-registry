import type { ArtifactKind } from '@mcp/contracts';
import { z } from 'zod';
import { utf8Size } from '@/lib/text.ts';

/**
 * One file of the set being edited:
 * - `kept` — the base version's file, unchanged (sent in `keep`; `text` may cache its content);
 * - `text` — edited in the browser, sent as a UTF-8 part;
 * - `upload` — picked from disk, sent as the `File` itself.
 */
export type DraftFile = {
  path: string;
  kind: 'kept' | 'text' | 'upload';
  text?: string;
  file?: File;
  size: number;
};

/** Unsaved editor state, kept in `sessionStorage` so a reload or a re-login does not lose it. */
export interface Draft {
  /** `userId` of the person who wrote it: another person signed in on the same tab never sees it. */
  user: string;
  /** The slug typed on the "new" page; the artifact's own slug when editing. */
  slug: string;
  /** Folder chosen on the "new" page. */
  folder?: string;
  /** Version the edit started from (0: nothing published yet); absent for a new artifact. */
  baseVersion?: number;
  message: string;
  files: DraftFile[];
  /** Files whose content is not here (uploads of a stored draft among them), to be uploaded again. */
  reupload: string[];
  /** The version whose text the edit began with, when that is not the published one. */
  from?: DraftFrom;
  /**
   * The paths the edit began with, and those of every version it was put over since: one of them that
   * is not in `files` is gone because the person wants it so.
   */
  began?: string[];
  /** A tool of a subagent that is typed into its field and not added yet. */
  typedTool?: string;
  /** The tools of a subagent that were chosen before "All tools" was. */
  toolsBefore?: string[];
}

export interface DraftFrom {
  kind: 'waiting' | 'rejected';
  versionId: string;
  /** The published version that its author, or the person who edits it, has put it over. */
  baseVersion: number;
}

/** An edited text file; its size in UTF-8 bytes. */
export const textFile = (path: string, text: string): DraftFile => ({
  path,
  kind: 'text',
  text,
  size: utf8Size(text),
});

const PREFIX = 'draft:';

/**
 * Storage key of an editor's draft: `draft:<kind>:<slug>`, `draft:<kind>:+new` on the "new" page
 * (no slug has a `+`, so an artifact slugged `new` keeps its own draft).
 */
export function draftKey(kind: ArtifactKind, slug?: string): string {
  return `${PREFIX}${kind}:${slug ?? '+new'}`;
}

/** While true (a sign-out is in progress or done), `saveDraft` writes nothing. */
let frozen = false;

/**
 * Stops draft writes (pending debounced saves, the editor's unmount flush) from the start of a
 * sign-out; `unfreezeDrafts()` undoes it when the sign-out fails or a person is signed in again.
 */
export function freezeDrafts(): void {
  frozen = true;
}

export function unfreezeDrafts(): void {
  frozen = false;
}

/** Removes every stored draft (after a sign-out: the next person on the tab must not see them). */
export function clearAllDrafts(): void {
  try {
    const keys: string[] = [];
    for (let i = 0; i < sessionStorage.length; i += 1) {
      const key = sessionStorage.key(i);
      if (key?.startsWith(PREFIX)) keys.push(key);
    }
    for (const key of keys) sessionStorage.removeItem(key);
  } catch {
    // Storage unavailable: nothing stored either.
  }
}

/**
 * Removes every stored draft not written by `user`, unreadable ones included (after a sign-in: a
 * draft another person left on this tab is never shown and must not linger).
 */
export function clearOtherUsersDrafts(user: string): void {
  try {
    const keys: string[] = [];
    for (let i = 0; i < sessionStorage.length; i += 1) {
      const key = sessionStorage.key(i);
      if (key?.startsWith(PREFIX) && ownerOf(sessionStorage.getItem(key)) !== user) keys.push(key);
    }
    for (const key of keys) sessionStorage.removeItem(key);
  } catch {
    // Storage unavailable: nothing stored either.
  }
}

/** The `user` of a stored draft, or undefined when it does not parse. */
function ownerOf(raw: string | null): string | undefined {
  if (raw === null) return undefined;
  try {
    const parsed = StoredDraft.safeParse(JSON.parse(raw));
    return parsed.success ? parsed.data.user : undefined;
  } catch {
    return undefined;
  }
}

const StoredFile = z.union([
  z.object({ path: z.string(), kind: z.literal('kept'), size: z.number() }),
  z.object({ path: z.string(), kind: z.literal('text'), text: z.string(), size: z.number() }),
]);

const StoredDraft = z.object({
  user: z.string(),
  slug: z.string(),
  folder: z.string().optional(),
  baseVersion: z.number().int().min(0).optional(),
  message: z.string(),
  files: z.array(StoredFile),
  reupload: z.array(z.string()),
  // A draft of an earlier version of this page has none.
  from: z
    .object({
      kind: z.enum(['waiting', 'rejected']),
      versionId: z.string(),
      baseVersion: z.number().int().min(0),
    })
    .optional(),
  began: z.array(z.string()).optional(),
  typedTool: z.string().optional(),
  toolsBefore: z.array(z.string()).optional(),
});

/**
 * The text a draft is stored as. Uploads are not in it (a `File` does not survive serialization):
 * only their paths, in `reupload`. Cached base texts of kept files are dropped too.
 */
function serialize(d: Draft): string {
  const files: z.infer<typeof StoredFile>[] = [];
  const reupload = new Set(d.reupload);
  for (const f of d.files) {
    if (f.kind === 'kept') files.push({ path: f.path, kind: 'kept', size: f.size });
    else if (f.kind === 'text') {
      files.push({ path: f.path, kind: 'text', text: f.text ?? '', size: f.size });
    } else reupload.add(f.path);
  }
  const stored: z.infer<typeof StoredDraft> = {
    user: d.user,
    slug: d.slug,
    ...(d.folder === undefined ? {} : { folder: d.folder }),
    ...(d.baseVersion === undefined ? {} : { baseVersion: d.baseVersion }),
    message: d.message,
    files,
    reupload: [...reupload],
    ...(d.from === undefined ? {} : { from: d.from }),
    ...(d.began === undefined ? {} : { began: d.began }),
    ...(d.typedTool === undefined ? {} : { typedTool: d.typedTool }),
    ...(d.toolsBefore === undefined ? {} : { toolsBefore: d.toolsBefore }),
  };
  return JSON.stringify(stored);
}

/**
 * Stores the draft under `key` (`serialize`). Returns false when the browser refuses the write
 * (quota, disabled storage): the older draft under `key` is removed then, so it does not come back
 * later as if it were the latest, and the editor says the draft is not being kept. While frozen
 * nothing is written and there is nothing to report (true).
 */
export function saveDraft(key: string, d: Draft): boolean {
  if (frozen) return true;
  try {
    sessionStorage.setItem(key, serialize(d));
    return true;
  } catch {
    clearDraft(key);
    return false;
  }
}

/**
 * The draft `user` stored under `key`, or null when there is none, it does not parse, or another
 * person wrote it (that one is removed).
 */
export function loadDraft(key: string, user: string): Draft | null {
  let raw: string | null;
  try {
    raw = sessionStorage.getItem(key);
  } catch {
    return null;
  }
  if (raw === null) return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  const parsed = StoredDraft.safeParse(value);
  if (!parsed.success) return null;
  if (parsed.data.user !== user) {
    clearDraft(key);
    return null;
  }
  const { baseVersion, folder, from, began, typedTool, toolsBefore, ...rest } = parsed.data;
  return {
    ...rest,
    ...(folder === undefined ? {} : { folder }),
    ...(baseVersion === undefined ? {} : { baseVersion }),
    ...(from === undefined ? {} : { from }),
    ...(began === undefined ? {} : { began }),
    ...(typedTool === undefined ? {} : { typedTool }),
    ...(toolsBefore === undefined ? {} : { toolsBefore }),
  };
}

/** Removes the draft under `key`; with `only`, not when another one has been stored there since. */
export function clearDraft(key: string, only?: Draft): void {
  try {
    if (only && sessionStorage.getItem(key) !== serialize(only)) return;
    sessionStorage.removeItem(key);
  } catch {
    // Storage unavailable: nothing stored either.
  }
}
