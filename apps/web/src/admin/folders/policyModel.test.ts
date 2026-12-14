import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import type { AccessValue } from '../access/accessModel.ts';
import { policyBodyOf, policyErrorOf, policyFormOf, type PolicyForm } from './policyModel.ts';

const all: AccessValue = { kind: 'all', groups: [], groupsDraft: '', users: [] };
const groups = (g: string[], users: string[] = []): AccessValue => ({
  kind: 'groups',
  groups: g,
  groupsDraft: '',
  users,
});
const open: PolicyForm = policyFormOf();

describe('policyFormOf', () => {
  it('reads no policy as the open default, reviewers an empty group list to choose from', () => {
    expect(open).toEqual({
      visibility: all,
      publishers: all,
      review: 'none',
      reviewers: groups([]),
    });
  });

  it('reads a policy with reviewers', () => {
    expect(
      policyFormOf({
        visibility: { kind: 'groups', groups: ['eng'] },
        publishers: { kind: 'all' },
        review: 'required',
        reviewers: { kind: 'all' },
      }),
    ).toEqual({ visibility: groups(['eng']), publishers: all, review: 'required', reviewers: all });
  });
});

describe('policyBodyOf', () => {
  it('drops reviewers when review is none', () =>
    expect(policyBodyOf({ ...open, review: 'none', reviewers: groups(['x']) })).toEqual({
      ok: true,
      body: { visibility: { kind: 'all' }, publishers: { kind: 'all' }, review: 'none' },
    }));

  it('sends reviewers when review is required', () =>
    expect(policyBodyOf({ ...open, review: 'required', reviewers: groups(['qa']) })).toEqual({
      ok: true,
      body: {
        visibility: { kind: 'all' },
        publishers: { kind: 'all' },
        review: 'required',
        reviewers: { kind: 'groups', groups: ['qa'] },
      },
    }));

  it('a groups access with nothing listed is refused under its groups field', () => {
    expect(policyBodyOf({ ...open, publishers: groups([]) })).toEqual({
      ok: false,
      errors: { publishers: { groups: strings.form.accessEmpty } },
    });
  });

  it('switching review on without choosing reviewers is refused under the reviewers', () => {
    expect(policyBodyOf({ ...open, review: 'required' })).toEqual({
      ok: false,
      errors: { reviewers: { groups: strings.form.accessEmpty } },
    });
  });

  it('accepts a groups access that lists only people', () => {
    const id = '11111111-1111-4111-8111-111111111111';
    expect(policyBodyOf({ ...open, publishers: groups([], [id]) })).toEqual({
      ok: true,
      body: {
        visibility: { kind: 'all' },
        publishers: { kind: 'groups', groups: [], users: [id] },
        review: 'none',
      },
    });
  });

  it('an issue naming no access field is a form-level error, not a visibility one', () => {
    const bad: PolicyForm = { ...open };
    Reflect.set(bad, 'review', 'sometimes');
    expect(policyBodyOf(bad)).toEqual({
      ok: false,
      errors: {},
      form: strings.form.invalid,
    });
  });

  it('refuses a group name with a NUL character', () => {
    expect(policyBodyOf({ ...open, visibility: groups(['a\u0000b']) })).toEqual({
      ok: false,
      errors: { visibility: { groups: strings.policy.groupNul } },
    });
  });
});

describe('policyErrorOf', () => {
  it('maps "reviewers.groups: …" to the reviewers groups field', () => {
    expect(policyErrorOf('invalid_request', 'reviewers.groups: must have 1-50 items')).toEqual({
      field: 'reviewers',
      sub: 'groups',
      text: 'must have 1-50 items',
    });
  });

  it('maps an indexed path to its list', () => {
    expect(policyErrorOf('invalid_request', 'visibility.users.2: must be a UUID')).toEqual({
      field: 'visibility',
      sub: 'users',
      text: 'must be a UUID',
    });
    expect(
      policyErrorOf('invalid_request', 'publishers.groups.0: must be 1-200 characters'),
    ).toEqual({ field: 'publishers', sub: 'groups', text: 'must be 1-200 characters' });
  });

  it('leaves other messages to the form', () => {
    expect(policyErrorOf('invalid_request', 'review: is required')).toBeUndefined();
    expect(policyErrorOf('invalid_access', 'unknown user x')).toBeUndefined();
  });
});
