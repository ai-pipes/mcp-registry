import { describe, expect, it } from 'vite-plus/test';
import { ENTRY_FILE, artifactUrl } from './kinds.ts';

describe('artifactUrl', () => {
  it('builds the pages and encodes the slug', () => {
    expect(artifactUrl('skill')).toBe('/skills');
    expect(artifactUrl('subagent', undefined, 'new')).toBe('/subagents/new');
    expect(artifactUrl('skill', 'a b', 'history')).toBe('/skills/a%20b/history');
    expect(artifactUrl('subagent', 'x')).toBe('/subagents/x');
  });

  it('gives the list page for a sub-page without a slug', () => {
    expect(artifactUrl('skill', undefined, 'edit')).toBe('/skills');
  });
});

describe('ENTRY_FILE', () => {
  it('names the entry file of each kind', () => {
    expect(ENTRY_FILE).toEqual({ skill: 'SKILL.md', subagent: 'SUBAGENT.md' });
  });
});
