import { describe, expect, it } from 'vite-plus/test';
import { accessFieldOf, accessInputOf, accessValueOf } from './accessModel.ts';

const UID = '11111111-1111-4111-8111-111111111111';

describe('accessValueOf', () => {
  it('reads nothing as everyone', () => {
    expect(accessValueOf()).toEqual({ kind: 'all', groups: [], groupsDraft: '', users: [] });
  });

  it('copies groups and people of a groups access', () => {
    expect(accessValueOf({ kind: 'groups', groups: ['ops'], users: [UID] })).toEqual({
      kind: 'groups',
      groups: ['ops'],
      groupsDraft: '',
      users: [UID],
    });
    expect(accessValueOf({ kind: 'groups', groups: ['ops'] }).users).toEqual([]);
  });
});

describe('accessInputOf', () => {
  it('keeps a typed group and sends users only when someone is named', () => {
    expect(
      accessInputOf({ kind: 'groups', groups: ['ops'], groupsDraft: ' dev ', users: [] }),
    ).toEqual({ kind: 'groups', groups: ['ops', 'dev'] });
    expect(
      accessInputOf({ kind: 'groups', groups: ['ops'], groupsDraft: 'ops', users: [UID] }),
    ).toEqual({ kind: 'groups', groups: ['ops'], users: [UID] });
  });

  it('everyone carries no lists', () => {
    expect(accessInputOf({ kind: 'all', groups: ['ops'], groupsDraft: 'x', users: [UID] })).toEqual(
      { kind: 'all' },
    );
  });
});

describe('accessFieldOf', () => {
  it('sends invalid_access about people to the people field, the rest to groups', () => {
    expect(accessFieldOf('invalid_access', `unknown user ${UID}`)).toBe('users');
    expect(accessFieldOf('invalid_access', 'list at most 100 people')).toBe('users');
    expect(accessFieldOf('invalid_access', 'group names must not contain a NUL character')).toBe(
      'groups',
    );
  });

  it('knows no other code', () => {
    expect(accessFieldOf('invalid_auth', 'unknown user x')).toBeUndefined();
  });
});
