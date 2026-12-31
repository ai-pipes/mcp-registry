import { describe, expect, it } from 'vite-plus/test';
import { ENTRY_FILE, artifactUrl, compareUrl, reviewUrl } from './kinds.ts';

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

describe('compareUrl', () => {
  it('is the comparison of two versions, or of one with the version that waits', () => {
    expect(compareUrl('skill', 'a b', 1, 3)).toBe('/skills/a%20b/diff?from=1&to=3');
    expect(compareUrl('subagent', 'x', 0, 'pending')).toBe('/subagents/x/diff?from=0&to=pending');
  });
});

describe('ENTRY_FILE', () => {
  it('names the entry file of each kind', () => {
    expect(ENTRY_FILE).toEqual({ skill: 'SKILL.md', subagent: 'SUBAGENT.md' });
  });
});

describe('reviewUrl', () => {
  it('is the review page of the artifact, the slug encoded', () => {
    expect(reviewUrl('skill', 'deploy-docker')).toBe('/reviews/skill/deploy-docker');
    expect(reviewUrl('subagent', 'a/b')).toBe('/reviews/subagent/a%2Fb');
  });
});
