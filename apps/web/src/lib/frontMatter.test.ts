import { describe, expect, it } from 'vite-plus/test';
import {
  frontMatterName,
  goReadsAsString,
  splitFrontMatter,
  withoutFrontMatter,
  yamlString,
} from './frontMatter.ts';

describe('splitFrontMatter (the server grammar)', () => {
  it.each([
    ['---\nname: a\n---\n# Body\n', { yaml: 'name: a', body: '# Body\n' }],
    ['﻿---\r\nname: a\r\n---\r\nb\r\n', { yaml: 'name: a', body: 'b\n' }],
    ['---\nname: a\n---', { yaml: 'name: a', body: '' }],
    ['---\n---\nbody', { yaml: '', body: 'body' }],
    ['---\n---', { yaml: '', body: '' }],
    ['---\na\n----\n---\nx', { yaml: 'a\n----', body: 'x' }],
  ])('splits %j', (text, parts) => {
    expect(splitFrontMatter(text)).toEqual(parts);
  });

  it.each([
    'no front matter',
    '---\nunterminated\n',
    '---\nname: a\n---  \ntext',
    ' ---\na\n---\n',
  ])('finds no block in %j', (text) => {
    expect(splitFrontMatter(text)).toBeNull();
  });
});

describe('withoutFrontMatter', () => {
  it.each([
    ['---\nname: a\n---\n# Body\n', '# Body\n'],
    ['---\r\nname: a\r\n---\r\n# Body', '# Body'],
    ['---\nname: a\n---', ''],
  ])('strips the front matter of %j', (md, body) => {
    expect(withoutFrontMatter(md)).toBe(body);
  });

  it.each([
    '# No front matter\n---\nx\n---\n',
    'text ---\na\n---\n',
    '---\nunterminated\n',
    // The server finds no closing line here either (it refuses such an entry file).
    '---\nname: a\n---  \ntext',
  ])('keeps %j as it is', (md) => {
    expect(withoutFrontMatter(md)).toBe(md);
  });
});

describe('goReadsAsString (yaml.v3 plain scalar resolution)', () => {
  // Each verified against go.yaml.in/yaml/v3 v3.0.5 (the server's decoder).
  it.each([
    '0b101',
    '0B1',
    '1_000',
    '0x_1f',
    '-0b1',
    '+0b1',
    '1_0.5',
    '0_1',
    '00',
    '9_',
    '1__0',
    '0O17',
    '-0o7',
    '0X1F',
    '+1',
    '08',
    '09.5',
    '1.',
    '1e3',
    '1_e3',
    '.5',
    '.5_0',
    '+.5',
    '9999999999999999999999',
    'true',
    'False',
    'NULL',
    '~',
    '',
    '.nan',
    '.Inf',
    '-.INF',
  ])('%j is not a string', (s) => {
    expect(goReadsAsString(s)).toBe(false);
  });

  it.each([
    'deploy-docker',
    '0b',
    '0o8',
    '0x',
    '0x1p3',
    '1e',
    '+',
    '._5',
    '.e3',
    'yes',
    'on',
    '2001-12-14', // a timestamp: the server keeps it as text
    '<<',
    '1-0',
  ])('%j is a string', (s) => {
    expect(goReadsAsString(s)).toBe(true);
  });
});

describe('yamlString', () => {
  it('quotes a scalar the server would not read as a string, and only such a one', () => {
    expect(yamlString('0b101')).toBe('"0b101"');
    expect(yamlString('1e3')).toBe('"1e3"');
    expect(yamlString('deploy-docker')).toBe('deploy-docker');
  });
});

describe('frontMatterName', () => {
  it.each([
    ['---\nname: deploy\ndescription: d\n---\n# x\n', 'deploy'],
    ['﻿---\r\nname: "quoted"\r\n---\r\n', 'quoted'],
    ['---\nname: "0b101"\n---\n', '0b101'],
    ['---\nname: 0b101\n---\n', null],
    ['---\nname: 12\n---\n', null],
    ['---\ndescription: d\n---\n', null],
    ['---\nname: [unclosed\n---\n', null],
    ['no front matter', null],
  ])('reads the name of %j', (md, name) => {
    expect(frontMatterName(md)).toBe(name);
  });
});
