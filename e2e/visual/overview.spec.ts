import type { Route } from '@playwright/test';
import {
  CALLS_SUMMARY,
  CHANGES,
  EXPIRING,
  FAILING,
  NOBODY_CALLED,
  SERVERS,
  USERS,
  WORKING_SERVERS,
} from '../../apps/web/visual/data.ts';
import { expect, expectNoOverflow, test, type Api } from './page.ts';

const json =
  (body: unknown) =>
  (route: Route): Promise<void> =>
    route.fulfill({ json: body });

const problems: Api = {
  'GET /api/servers': json(SERVERS),
  'GET /api/calls/failing': json(FAILING),
  'GET /api/users/expiring-tokens': json(EXPIRING),
  'GET /api/users': json(USERS),
  'GET /api/calls/summary': json(CALLS_SUMMARY),
  'GET /api/audit': json(CHANGES),
};
const calm: Api = {
  ...problems,
  'GET /api/servers': json(WORKING_SERVERS),
  'GET /api/calls/failing': json([]),
  'GET /api/users/expiring-tokens': json([]),
};
const unused: Api = {
  ...calm,
  'GET /api/calls/summary': json(NOBODY_CALLED),
  'GET /api/audit': json([]),
};

for (const { name, api, heading } of [
  { name: 'problems', api: problems, heading: '7 problems in the gateway' },
  { name: 'nothing wrong', api: calm, heading: 'The gateway works' },
  { name: 'no calls', api: unused, heading: 'The gateway works' },
]) {
  test(`overview, ${name}: nothing scrolls sideways`, async ({ page, visual }) => {
    await visual.open('/admin', { theme: 'light', width: 900, api });
    await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
    await expect(page.getByText('Loading…')).toHaveCount(0);
    // The page, its cards, their rows and their sentences.
    await expectNoOverflow(page, 'html, section, section li, section p');
  });
}
