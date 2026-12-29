import { describe, expect, it } from 'vite-plus/test';
import { versionView } from '../../test/fixtures.ts';
import { versionMessage } from './versionMessage.ts';

describe('versionMessage', () => {
  it.each([
    ['what the author wrote', { message: 'Clearer steps' }, 'Clearer steps'],
    ['no message', { message: null }, undefined],
    ['an empty one', { message: '' }, undefined],
    [
      'what the server writes for a restored version',
      { message: 'Rollback to version 3', restoredFrom: 3 },
      undefined,
    ],
    [
      'the same words by an author',
      { message: 'Rollback to version 3', restoredFrom: null },
      'Rollback to version 3',
    ],
    [
      'other words of a restored version',
      { message: 'Rollback to version 4', restoredFrom: 3 },
      'Rollback to version 4',
    ],
  ])('%s', (_, version, message) => {
    expect(versionMessage(versionView(version))).toBe(message);
  });
});
