import { describe, expect, it } from 'vite-plus/test';
import { withoutFrontMatter } from './frontMatter.ts';

describe('withoutFrontMatter', () => {
  it.each([
    ['---\nname: a\n---\n# Body\n', '# Body\n'],
    ['---\r\nname: a\r\n---\r\n# Body', '# Body'],
    ['---\nname: a\n---', ''],
    ['---\nname: a\n---  \ntext', 'text'],
  ])('strips the front matter of %j', (md, body) => {
    expect(withoutFrontMatter(md)).toBe(body);
  });

  it.each(['# No front matter\n---\nx\n---\n', 'text ---\na\n---\n', '---\nunterminated\n'])(
    'keeps %j as it is',
    (md) => {
      expect(withoutFrontMatter(md)).toBe(md);
    },
  );
});
