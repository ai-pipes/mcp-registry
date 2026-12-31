import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import {
  clearAllDrafts,
  clearDraft,
  clearOtherUsersDrafts,
  draftKey,
  freezeDrafts,
  loadDraft,
  saveDraft,
  unfreezeDrafts,
  type Draft,
} from './draft.ts';

afterEach(() => {
  vi.restoreAllMocks();
  sessionStorage.clear();
  unfreezeDrafts();
});

const KEY = draftKey('skill', 'demo');

const draft: Draft = {
  user: 'u1',
  slug: 'demo',
  baseVersion: 3,
  message: 'wip',
  files: [
    { path: 'SKILL.md', kind: 'text', text: '---\nname: demo\n---\n', size: 19 },
    { path: 'a.md', kind: 'kept', text: 'base text', size: 9 },
    {
      path: 'logo.png',
      kind: 'upload',
      file: new File([new Uint8Array([1])], 'logo.png'),
      size: 1,
    },
  ],
  reupload: [],
};

describe('draft', () => {
  it('is stored in sessionStorage under draft:<kind>:<slug>, draft:<kind>:+new for a new one', () => {
    expect(KEY).toBe('draft:skill:demo');
    expect(draftKey('subagent')).toBe('draft:subagent:+new');
    // An artifact slugged `new` (made before the slug was reserved) keeps its own draft.
    expect(draftKey('skill', 'new')).not.toBe(draftKey('skill'));
    saveDraft(KEY, draft);
    expect(sessionStorage.getItem('draft:skill:demo')).not.toBeNull();
    expect(sessionStorage.getItem('draft:subagent:demo')).toBeNull();
  });

  it('round-trips text and kept files; uploads become "upload again" paths', () => {
    saveDraft(KEY, draft);
    expect(loadDraft(KEY, 'u1')).toEqual({
      user: 'u1',
      slug: 'demo',
      baseVersion: 3,
      message: 'wip',
      files: [
        { path: 'SKILL.md', kind: 'text', text: '---\nname: demo\n---\n', size: 19 },
        { path: 'a.md', kind: 'kept', size: 9 },
      ],
      reupload: ['logo.png'],
    });
    expect(sessionStorage.getItem(KEY)).not.toContain('base text');
  });

  it('a draft with baseVersion 0 round-trips', () => {
    saveDraft(KEY, { ...draft, baseVersion: 0, files: [] });
    expect(loadDraft(KEY, 'u1')?.baseVersion).toBe(0);
  });

  it('remembers the version its text began with; a draft without one still loads', () => {
    const from = { kind: 'waiting', versionId: 'v', baseVersion: 2 } as const;
    saveDraft(KEY, { ...draft, files: [], from });
    expect(loadDraft(KEY, 'u1')?.from).toEqual(from);
    saveDraft(KEY, { ...draft, files: [] });
    expect(loadDraft(KEY, 'u1')).not.toHaveProperty('from');
  });

  it('remembers a tool that was typed and not added, and the tools set aside', () => {
    saveDraft(KEY, { ...draft, files: [], typedTool: 'mcp__a__b', toolsBefore: ['Read'] });
    expect(loadDraft(KEY, draft.user)).toMatchObject({
      typedTool: 'mcp__a__b',
      toolsBefore: ['Read'],
    });
    saveDraft(KEY, { ...draft, files: [] });
    expect(loadDraft(KEY, draft.user)).not.toHaveProperty('toolsBefore');
  });

  it('remembers the paths the edit began with; a draft without them still loads', () => {
    saveDraft(KEY, { ...draft, files: [], began: ['a.md', 'gone.md'] });
    expect(loadDraft(KEY, 'u1')?.began).toEqual(['a.md', 'gone.md']);
    saveDraft(KEY, { ...draft, files: [] });
    expect(loadDraft(KEY, 'u1')).not.toHaveProperty('began');
  });

  it('keeps paths still waiting for an upload across saves', () => {
    const key = draftKey('skill');
    saveDraft(key, { user: 'u1', slug: '', message: '', files: [], reupload: ['x.bin'] });
    expect(loadDraft(key, 'u1')?.reupload).toEqual(['x.bin']);
  });

  it('stores and restores the folder of a new artifact', () => {
    const key = draftKey('skill');
    saveDraft(key, {
      user: 'u1',
      slug: 'x',
      folder: 'devops',
      message: '',
      files: [],
      reupload: [],
    });
    expect(loadDraft(key, 'u1')?.folder).toBe('devops');
    saveDraft(key, { user: 'u1', slug: 'x', message: '', files: [], reupload: [] });
    expect(loadDraft(key, 'u1')).toEqual({
      user: 'u1',
      slug: 'x',
      message: '',
      files: [],
      reupload: [],
    });
  });

  it('returns null when there is no draft or it is not a draft', () => {
    expect(loadDraft(KEY, 'u1')).toBeNull();
    sessionStorage.setItem(KEY, '{"files": 1}');
    expect(loadDraft(KEY, 'u1')).toBeNull();
    sessionStorage.setItem(KEY, 'not json');
    expect(loadDraft(KEY, 'u1')).toBeNull();
    sessionStorage.setItem(KEY, JSON.stringify({ ...draft, files: [], baseVersion: -1 }));
    expect(loadDraft(KEY, 'u1')).toBeNull();
  });

  it('clearDraft removes it', () => {
    saveDraft(KEY, draft);
    clearDraft(KEY);
    expect(loadDraft(KEY, 'u1')).toBeNull();
  });

  it("is never returned to another user, and that user's load removes it", () => {
    saveDraft(KEY, draft);
    expect(loadDraft(KEY, 'u2')).toBeNull();
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('clearAllDrafts removes every draft:* key and nothing else', () => {
    saveDraft(KEY, draft);
    saveDraft(draftKey('subagent'), draft);
    sessionStorage.setItem('other', 'x');
    clearAllDrafts();
    expect(Object.keys(sessionStorage)).toEqual(['other']);
  });

  it('writes nothing while frozen (a sign-out is in progress)', () => {
    freezeDrafts();
    saveDraft(KEY, draft);
    expect(sessionStorage.getItem(KEY)).toBeNull();
    unfreezeDrafts();
    saveDraft(KEY, draft);
    expect(sessionStorage.getItem(KEY)).not.toBeNull();
  });

  it('reports a stored draft as saved, and a frozen write as nothing to report', () => {
    expect(saveDraft(KEY, draft)).toBe(true);
    freezeDrafts();
    expect(saveDraft(KEY, draft)).toBe(true);
  });

  it('a write the browser refuses (quota) removes the stale draft and reports it', () => {
    saveDraft(KEY, { ...draft, message: 'old' });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });
    expect(saveDraft(KEY, draft)).toBe(false);
    // The older draft must not come back on the next visit as if it were the latest.
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('clearOtherUsersDrafts removes drafts another user wrote and unreadable ones, nothing else', () => {
    saveDraft(KEY, draft);
    saveDraft(draftKey('subagent'), { ...draft, user: 'u2' });
    sessionStorage.setItem(draftKey('skill', 'broken'), 'not json');
    sessionStorage.setItem('other', 'x');
    clearOtherUsersDrafts('u1');
    expect(Object.keys(sessionStorage).toSorted()).toEqual([KEY, 'other']);
  });
});
