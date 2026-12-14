import { describe, expect, it } from 'vite-plus/test';
import { frontMatterName, withoutFrontMatter } from './frontMatter.ts';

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

describe('frontMatterName', () => {
  it.each([
    ['---\nname: deploy\ndescription: d\n---\n# x\n', 'deploy'],
    ['\uFEFF---\r\nname: "quoted"\r\n---\r\n', 'quoted'],
    ['---\nname: 12\n---\n', null],
    ['---\ndescription: d\n---\n', null],
    ['---\nname: [unclosed\n---\n', null],
    ['no front matter', null],
  ])('reads the name of %j', (md, name) => {
    expect(frontMatterName(md)).toBe(name);
  });
});
