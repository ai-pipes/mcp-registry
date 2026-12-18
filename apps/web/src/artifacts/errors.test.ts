import { describe, expect, it } from 'vite-plus/test';
import { ApiError } from '@/api/errors.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';

describe('artifactErrorText', () => {
  it('shows the server message for artifact codes and the generic text otherwise', () => {
    expect(
      artifactErrorText(
        new ApiError(422, 'invalid_frontmatter', 'frontmatter "name" must be a non-empty string'),
      ),
    ).toBe('frontmatter "name" must be a non-empty string');
    expect(artifactErrorText(new ApiError(500, 'internal', 'Internal error'))).toBe(
      strings.errors.http(500),
    );
    expect(artifactErrorText(new ApiError(409, 'server_conflict', 'x'))).toBe(
      strings.errors.codes.server_conflict,
    );
  });

  it('never shows the message of a 401 or of a 5xx, even with an artifact code', () => {
    expect(artifactErrorText(new ApiError(401, 'forbidden', 'secret'))).toBe(
      strings.errors.http(401),
    );
    expect(artifactErrorText(new ApiError(500, 'not_found', 'secret'))).toBe(
      strings.errors.http(500),
    );
    expect(artifactErrorText(new Error('boom'))).toBe(strings.errors.unknown);
  });
});
