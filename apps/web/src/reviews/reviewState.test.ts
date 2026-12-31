import type { ReviewItem } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import {
  artifactSummary,
  artifactView,
  folderView,
  reviewItem,
  versionView,
} from '../../test/fixtures.ts';
import { decisionFor, filterReviews, isStale } from './reviewState.ts';

const pending = versionView({ number: null, state: 'pending', baseVersion: 3, authorId: 'anna' });
const view = artifactView({ version: 3, hasPending: true, pending });
const reviewed = folderView({ review: 'required', canReview: true });
const notMine = folderView({ review: 'required', canReview: false });

const anna = { userId: 'anna', isAdmin: false };
const boris = { userId: 'boris', isAdmin: false };
const admin = { userId: 'maria', isAdmin: true };

describe('isStale', () => {
  it.each([
    ['made from the current one', 3, 3, false],
    ['made from an older one', 3, 4, true],
    ['the first one, nothing is published', 0, null, false],
    ['the first one, something is published by now', 0, 1, true],
  ])('%s', (_, baseVersion, version, stale) => {
    expect(isStale({ version, pending: { ...pending, baseVersion } })).toBe(stale);
  });

  it('is not said of what does not wait', () => {
    expect(isStale({ version: 3, pending: null })).toBe(false);
  });
});

describe('decisionFor', () => {
  const decide = { may: 'decide', own: false, approve: 'yes' };

  it.each([
    ['a reviewer', reviewed, boris, decide],
    ['the author, also one who reviews', reviewed, anna, { may: 'withdraw' }],
    ['an administrator', reviewed, admin, decide],
    [
      'an administrator who wrote it',
      reviewed,
      { ...anna, isAdmin: true },
      { ...decide, own: true },
    ],
    ['somebody who does not review', notMine, boris, { may: 'read' }],
    ['an administrator without the review', folderView(), admin, decide],
    ['a former reviewer without the review', folderView(), boris, { may: 'read' }],
    ['the author without the review', folderView(), anna, { may: 'withdraw' }],
    // Only its author and those who review are shown a version that waits.
    ['somebody, of a folder that is not known', undefined, boris, decide],
    ['the author, of a folder that is not known', undefined, anna, { may: 'withdraw' }],
  ])('%s', (_, folder, me, expected) => {
    expect(decisionFor(view, folder, me)).toEqual(expected);
  });

  it('nobody approves what was made from an older version, and it can be rejected', () => {
    const old = { ...view, version: 4 };
    expect(decisionFor(old, reviewed, admin)).toEqual({ ...decide, approve: 'stale' });
    expect(decisionFor(old, reviewed, boris)).toEqual({ ...decide, approve: 'stale' });
  });

  it.each([
    ['folder', view, folderView({ status: 'archived', canReview: true })],
    ['artifact', { ...view, status: 'archived' as const }, reviewed],
    ['folder', { ...view, status: 'archived' as const }, folderView({ status: 'archived' })],
    ['artifact', { ...view, status: 'archived' as const }, undefined],
  ])('nobody decides in an archive: the %s', (why, of, folder) => {
    for (const me of [anna, boris, admin]) {
      expect(decisionFor(of, folder, me)).toEqual({ may: 'nothing', why });
    }
  });
});

const item = (slug: string, artifact = {}, version = {}): ReviewItem =>
  reviewItem({
    artifact: artifactSummary({ slug, name: slug, ...artifact }),
    pending: { ...pending, authorName: 'Anna', ...version },
  });

describe('filterReviews', () => {
  const rows = [
    item('sql-style', {}, { message: 'Safer joins' }),
    item('handover', { version: null }, { baseVersion: 0, authorName: 'Oleg' }),
    item('helper', { kind: 'subagent', folder: { slug: 'ops', name: 'Operations' } }),
    item('old-text', {}, { restoredFrom: 1, message: 'Rollback to version 1' }),
  ];
  const any = { q: '', folder: '', change: '', type: '' } as const;
  const found = (f: Partial<Parameters<typeof filterReviews>[1]>) =>
    filterReviews(rows, { ...any, ...f }).map(({ artifact }) => artifact.slug);

  it.each([
    [{}, ['sql-style', 'handover', 'helper', 'old-text']],
    [{ q: ' SQL ' }, ['sql-style']],
    [{ q: 'oleg' }, ['handover']],
    [{ q: 'safer' }, ['sql-style']],
    // Not on the page: the server's words about a restored version.
    [{ q: 'rollback' }, []],
    [{ folder: 'ops' }, ['helper']],
    [{ change: 'new' as const }, ['handover']],
    [{ change: 'update' as const, type: 'skill' as const }, ['sql-style', 'old-text']],
    [{ type: 'subagent' as const }, ['helper']],
  ])('%o', (filter, slugs) => {
    expect(found(filter)).toEqual(slugs);
  });
});
