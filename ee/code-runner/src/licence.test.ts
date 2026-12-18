// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// The licence check refuses what ee/platform/license refuses, and its cache never outlives a key.
import { describe, expect, it } from 'vite-plus/test';
import { day, foreignKey, issue, now, testKeys } from '../test/licences.ts';
import { LicenceCache, checkLicence } from './licence.ts';

const at = new Date(now);
const check = (key: string | undefined) => checkLicence(key, at, testKeys);

describe('checkLicence', () => {
  it('takes a good key, which the built-in keys do not know', () => {
    expect(check(issue())).toBe('ok');
    expect(checkLicence(issue(), at)).toBe('invalid');
  });

  it.each([
    ['no key', undefined, 'missing'],
    ['an empty key', '', 'missing'],
    ['not a key', 'mrl1.e30.AAAA', 'invalid'],
    ['a foreign signature', issue({}, foreignKey), 'invalid'],
    ['an unknown kid', issue({ kid: 'other' }), 'invalid'],
    ['version 2', issue({ v: 2 }), 'invalid'],
    ['no version', issue({ v: undefined }), 'invalid'],
    ['exp equal to iat', issue({ iat: now - day, exp: now - day }), 'invalid'],
    ['exp before iat', issue({ iat: now - day, exp: now - 2 * day }), 'invalid'],
    ['a blank customer', issue({ customer: '  ' }), 'invalid'],
    ['no customer', issue({ customer: undefined }), 'invalid'],
    ['zero seats', issue({ seats: 0 }), 'invalid'],
    ['a fraction of a seat', issue({ seats: 1.5 }), 'invalid'],
    ['a blank feature', issue({ features: ['code_mode', ' '] }), 'invalid'],
    ['a date that is not RFC 3339', issue({ exp: '2027-07-01' }), 'invalid'],
    ['a time with no zone', issue({ exp: '2027-07-01T00:00:00' }), 'invalid'],
    ['a month 13', issue({ exp: '2027-13-01T00:00:00Z' }), 'invalid'],
    ['no code_mode', issue({ features: ['scim'] }), 'no_feature'],
    ['no features', issue({ features: null }), 'no_feature'],
    ['expired 15 days ago', issue({ exp: now - 15 * day }), 'expired'],
    ['a trial past exp', issue({ exp: now - 1000, trial: true }), 'expired'],
  ])('%s', (_name, key, answer) => {
    expect(check(key)).toBe(answer);
  });

  // As Go's time.Parse(time.RFC3339): see the Go output these cases were checked against.
  it.each([
    ['2027-02-31T00:00:00Z', false],
    ['2027-02-29T00:00:00Z', false],
    ['2028-02-29T00:00:00Z', true],
    ['2027-07-01T24:00:00Z', false],
    ['2027-07-01T00:60:00Z', false],
    ['2027-07-01T00:00:60Z', false],
    ['2027-00-01T00:00:00Z', false],
    ['2027-07-00T00:00:00Z', false],
    ['2027-07-01T00:00:00+24:00', true],
    ['2027-07-01T00:00:00+25:00', false],
    ['2027-07-01T00:00:00+02:60', true],
    ['2027-07-01T00:00:00+02:61', false],
    ['2027-07-01T00:00:00-00:00', true],
    ['2027-07-01T00:00:00,5Z', true],
    ['2027-07-01T00:00:00.Z', false],
    ['2027-07-01t00:00:00Z', false],
    ['2027-07-01T00:00:00z', false],
    ['2027-07-01T1:00:00Z', true],
  ])('exp %s is RFC 3339: %s', (exp, good) => {
    expect(check(issue({ exp }))).toBe(good ? 'ok' : 'invalid');
  });

  it('an offset counts: +24:00 ends a day earlier', () => {
    expect(checkLicence(issue({ exp: '2027-06-01T12:00:00+24:00' }), at, testKeys)).toBe('ok');
    // 2027-06-01T12:00+24:00 is 2027-05-31T12:00Z: its grace ends 14 days later.
    const graceEnd = Date.parse('2027-05-31T12:00:00Z') + 14 * day;
    expect(
      checkLicence(issue({ exp: '2027-06-01T12:00:00+24:00' }), new Date(graceEnd), testKeys),
    ).toBe('expired');
    expect(
      checkLicence(issue({ exp: '2027-06-01T12:00:00+24:00' }), new Date(graceEnd - 1), testKeys),
    ).toBe('ok');
  });

  it.each([
    ['expired 3 days ago', issue({ exp: now - 3 * day })],
    ['an offset time', issue({ exp: '2027-07-01T00:00:00+02:00' })],
    ['fractional seconds', issue({ exp: '2027-07-01T00:00:00.5Z' })],
    ['a trial before exp', issue({ exp: now + 1000, trial: true })],
  ])('%s is good', (_name, key) => {
    expect(check(key)).toBe('ok');
  });
});

describe('LicenceCache', () => {
  it('remembers a good key for 60 s', () => {
    let clock = now;
    const cache = new LicenceCache(testKeys, () => clock);
    const key = issue({ exp: now + 30 * day });
    expect(cache.check(key)).toBe('ok');
    clock += 59_999;
    expect(cache.check(key)).toBe('ok');
  });

  it('never past the end of the grace', () => {
    let clock = now;
    const cache = new LicenceCache(testKeys, () => clock);
    // Its grace ends 10 s from now.
    const key = issue({ exp: now - 14 * day + 10_000 });
    expect(cache.check(key)).toBe('ok');
    clock += 10_000;
    expect(cache.check(key)).toBe('expired');
  });

  it('never past exp for a trial', () => {
    let clock = now;
    const cache = new LicenceCache(testKeys, () => clock);
    const key = issue({ exp: now + 5_000, trial: true });
    expect(cache.check(key)).toBe('ok');
    clock += 5_000;
    expect(cache.check(key)).toBe('expired');
  });
});
