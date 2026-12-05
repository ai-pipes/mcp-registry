import { describe, expect, it } from 'vite-plus/test';
import { followClientRedirect, redirectTo } from './navigate.ts';

describe('redirectTo', () => {
  it.each(['javascript:alert(1)', 'data:text/html,x', '/relative', '//host'])(
    'refuses %s',
    (url) => {
      expect(() => redirectTo(url)).toThrow();
    },
  );
});

describe('followClientRedirect', () => {
  it.each([
    'javascript:alert(1)',
    'myapp://cb',
    'data:text/html,x',
    '/relative',
    '//host',
    'https://',
  ])('refuses %s', (url) => {
    expect(() => followClientRedirect(url)).toThrow();
  });
});
