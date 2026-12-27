import { describe, expect, it } from 'vite-plus/test';
import { userSummary } from '../../test/fixtures.ts';
import { activeUsers, peopleUsing } from './people.ts';

const USERS = [
  userSummary({ id: 'anna' }),
  userSummary({ id: 'boris' }),
  userSummary({ id: 'gone', disabled: true }),
  userSummary({ id: 'suspended', accessSuspendedAt: '2026-12-01T10:00:00Z' }),
  userSummary({ id: 'bot', kind: 'service' }),
  userSummary({ id: 'old-bot', kind: 'service', disabled: true }),
];
const called = (...ids: string[]) => ids.map((userId) => ({ userId, calls: 3, failed: 0 }));

describe('peopleUsing', () => {
  it('counts neither service accounts nor those who were turned off, in both numbers', () => {
    const callers = called('bot', 'gone', 'suspended', 'anna', 'removed');
    expect(peopleUsing(USERS, callers)).toEqual({ using: 1, of: 2 });
  });

  it('nobody called', () => {
    expect(peopleUsing(USERS, [])).toEqual({ using: 0, of: 2 });
  });
});

describe('activeUsers', () => {
  it('counts those who can use the gateway', () => {
    expect(activeUsers(USERS)).toEqual({ people: 2, accounts: 1 });
  });
});
