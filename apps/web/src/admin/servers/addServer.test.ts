import { describe, expect, it } from 'vite-plus/test';
import { errorsOf, prefixFrom, stepOf, STEPS } from './addServer.ts';

describe('prefixFrom', () => {
  it.each([
    ['YouTrack', 'youtrack'],
    ['My  Server!', 'my-server'],
    [' -- Git Hub -- ', 'git-hub'],
    ['1C Accounting', 'c-accounting'],
    ['2026', ''],
    ['Сервер', ''],
    ['', ''],
    ['a'.repeat(40), 'a'.repeat(32)],
    // The cut does not leave a dash at the end.
    [`${'a'.repeat(31)} b`, 'a'.repeat(31)],
  ])('of %j is %j', (name, prefix) => expect(prefixFrom(name)).toBe(prefix));
});

it('each field is on the step where the person meets it', () => {
  const fields = {
    address: ['slug', 'name', 'description', 'url'],
    signIn: [
      'kind',
      'header',
      'template',
      'authorizeUrl',
      'tokenUrl',
      'revokeUrl',
      'clientId',
      'scopes',
      'params',
      'secret',
    ],
    access: ['groups', 'users', 'timeoutMs', 'dailyLimit'],
  } as const;
  for (const step of STEPS) {
    expect(fields[step].map((field) => stepOf(field))).toEqual(fields[step].map(() => step));
  }
});

it('errorsOf keeps the errors that are asked for, or none at all', () => {
  const errors = { name: 'a', secret: 'b' };
  expect(errorsOf(errors, (field) => field === 'name')).toEqual({ name: 'a' });
  expect(errorsOf(errors, (field) => field === 'url')).toBeUndefined();
});
