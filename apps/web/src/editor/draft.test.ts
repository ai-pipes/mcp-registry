import { afterEach, describe, expect, it } from 'vite-plus/test';
import {
  clearAllDrafts,
  clearDraft,
  draftKey,
  freezeDrafts,
  loadDraft,
  saveDraft,
  unfreezeDrafts,
  type Draft,
} from './draft.ts';

afterEach(() => {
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
  it('is stored in sessionStorage under draft:<kind>:<slug>, draft:<kind>:new for a new one', () => {
    expect(KEY).toBe('draft:skill:demo');
    expect(draftKey('subagent', 'new')).toBe('draft:subagent:new');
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

  it('keeps paths still waiting for an upload across saves', () => {
    const key = draftKey('skill', 'new');
    saveDraft(key, { user: 'u1', slug: '', message: '', files: [], reupload: ['x.bin'] });
    expect(loadDraft(key, 'u1')?.reupload).toEqual(['x.bin']);
  });

  it('stores and restores the folder of a new artifact', () => {
    const key = draftKey('skill', 'new');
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
    saveDraft(draftKey('subagent', 'new'), draft);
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
});
