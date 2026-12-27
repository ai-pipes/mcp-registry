import { describe, expect, it } from 'vite-plus/test';
import { AuditQuery } from './audit.ts';

const codes = (n: number) => Array.from({ length: n }, (_, i) => `action.${i}`).join(',');
const LIST = 'must be 1 to 60 codes of up to 100 characters, separated by commas';

/** What is wrong with a query, by field; empty for a good one. */
const problems = (query: Record<string, string>) =>
  (AuditQuery.safeParse(query).error?.issues ?? []).map((i) => [i.path.join('.'), i.message]);

describe('AuditQuery', () => {
  it.each([
    ['one code', { actions: 'server.create' }],
    ['60 codes', { actions: codes(60) }],
    ['a code of 100 characters', { actions: `a,${'b'.repeat(100)}` }],
    ['100 characters that take two units each', { actions: '😀'.repeat(100) }],
    ['one action alone', { action: 'server.create' }],
  ])('takes %s', (_, query) => {
    expect(problems(query)).toEqual([]);
  });

  it.each([
    ['61 codes', { actions: codes(61) }, LIST],
    ['no code', { actions: '' }, LIST],
    ['an empty code among others', { actions: 'a,,b' }, LIST],
    ['an empty code at the end', { actions: 'a,' }, LIST],
    ['a code of 101 characters', { actions: `a,${'b'.repeat(101)}` }, LIST],
    ['actions beside action', { action: 'a', actions: 'b' }, 'cannot be combined with action'],
  ])('refuses %s', (_, query, message) => {
    expect(problems(query)).toEqual([['actions', message]]);
  });
});
