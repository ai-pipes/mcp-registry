import { describe, expect, it } from 'vite-plus/test';
import { versionView } from '../../test/fixtures.ts';
import { filterVersions } from './historyList.ts';

const v = (number: number, over: Parameters<typeof versionView>[0] = {}) => ({
  ...versionView(over),
  number,
});
const VERSIONS = [
  v(121),
  v(24, { message: 'Closes ticket 21', authorName: 'Boris' }),
  v(21, { message: 'Fixed the examples' }),
  v(12, { message: 'Rollback to version 2', restoredFrom: 2 }),
  v(2, { message: null, authorName: null }),
  v(1, { message: 'First cut', authorName: 'Robot 7' }),
];
const found = (q: string) => filterVersions(VERSIONS, q).map(({ number }) => number);

describe('filterVersions', () => {
  it('keeps everything, in its order, without a search', () => {
    expect(found('')).toEqual([121, 24, 21, 12, 2, 1]);
    expect(found('   ')).toEqual([121, 24, 21, 12, 2, 1]);
  });

  it.each(['21', ' version 21 ', 'Version  21'])(
    'takes the number in "%s" exactly, and a message with these digits',
    (q) => {
      expect(found(q)).toEqual([24, 21]);
    },
  );

  it('finds an author with the digits', () => {
    expect(found('7')).toEqual([1]);
  });

  it('looks for other words in the message and the author, without case', () => {
    expect(found('EXAMPLES')).toEqual([21]);
    expect(found('bor')).toEqual([24]);
    expect(found('version x')).toEqual([]);
  });

  it('finds an unknown author by the words the page shows', () => {
    expect(found('unknown user')).toEqual([2]);
  });

  it('does not look in the text of the server, which the page does not show', () => {
    expect(found('rollback')).toEqual([]);
    expect(found('2')).toEqual([24, 2]);
  });
});
