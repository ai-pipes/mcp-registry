import { describe, expect, it } from 'vite-plus/test';
import { ApiError } from '@/api/errors.ts';
import { strings } from '@/strings.ts';
import { versionView } from '../../test/fixtures.ts';
import { fieldOf, savedMessage } from './saveOutcome.ts';

const TAKEN = 'taken';

describe('fieldOf', () => {
  it.each([
    [new ApiError(409, 'exists', 'skill "x" already exists'), { field: 'slug', text: TAKEN }],
    [
      new ApiError(400, 'invalid_slug', 'invalid slug "X"'),
      { field: 'slug', text: 'invalid slug "X"' },
    ],
    [
      new ApiError(400, 'invalid_request', 'slug: too long'),
      { field: 'slug', text: 'slug: too long' },
    ],
    [
      new ApiError(400, 'invalid_request', 'folder: folder "a" is archived'),
      { field: 'folder', text: 'folder: folder "a" is archived' },
    ],
  ])('puts %s under its field', (error, expected) => {
    expect(fieldOf(error, TAKEN)).toEqual(expected);
  });

  it.each([
    new ApiError(400, 'invalid_request', 'message: too long'),
    new ApiError(422, 'invalid_frontmatter', 'frontmatter "name" must be a non-empty string'),
    new Error('boom'),
  ])('leaves %s to the form', (error) => {
    expect(fieldOf(error, TAKEN)).toBeNull();
  });
});

describe('savedMessage', () => {
  it('a published create or save names what happened', () => {
    expect(savedMessage(versionView({ number: 1 }), true, 'Created')).toBe('Created');
    expect(savedMessage(versionView({ number: 4 }), false, 'Created')).toBe(
      strings.editor.saved(4),
    );
  });

  it('a pending version is "Submitted for review", never a version number', () => {
    const pending = versionView({ number: null, state: 'pending', publishedAt: null });
    expect(savedMessage(pending, true, 'Created')).toBe(strings.artifacts.submittedForReview);
    expect(savedMessage(pending, false, 'Created')).toBe(strings.artifacts.submittedForReview);
  });
});
