import {
  ADMIN,
  CHANGED_FILES,
  clickhouse,
  FIRST_TEXT,
  FIRST_WAITS,
  QUEUE,
  TOO_LATE,
  TWO_FOUND,
  WAITING_CHANGES,
  withRules,
} from '../../apps/web/visual/data.ts';
import { LIGHT, PARTS, PHONE, REVIEWED, shown, world, type World } from './artifact.ts';
import { comeBack, expect, expectNoOverflow, LOOKS, send, test, type Api } from './page.ts';

// The queue of the versions that wait, and the page on which one of them is decided on.
const queue: Api = { 'GET /api/auth/me': send(ADMIN), 'GET /api/reviews': send(QUEUE) };

const CLICKHOUSE = '/api/artifacts/skill/clickhouse-guide';
const MAY_ALL = { review: 'required', canPublish: true, canReview: true } as const;
const update: World = {
  view: clickhouse('u2', 'Daniel Okafor'),
  me: ADMIN,
  folders: withRules('analytics', MAY_ALL),
  more: {
    [`GET ${CLICKHOUSE}/diff`]: send(WAITING_CHANGES),
    [`GET ${CLICKHOUSE}/checks`]: send(TWO_FOUND),
  },
};

for (const { theme, width, look } of LOOKS) {
  test(`the queue, ${look}`, async ({ page, visual }) => {
    await visual.open('/reviews', { theme, width, api: queue });
    await shown(page, `${QUEUE.length} versions`);
    await visual.expectPicture(`reviews-${look}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });

  test(`the review of a version, ${look}`, async ({ page, visual }) => {
    await visual.open('/reviews/skill/clickhouse-guide', { theme, width, api: world(update) });
    await shown(page, '1 file changed');
    await expect(page.getByText('looks like a GitHub token')).toBeVisible();
    await visual.expectPicture(`review-${look}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}

for (const { theme, width } of [LIGHT, PHONE]) {
  const look = `${theme}-${width}`;

  test(`nothing found in the queue, ${look}`, async ({ page, visual }) => {
    await visual.open('/reviews?q=kubernetes', { theme, width, api: queue });
    await shown(page, 'Nothing found');
    await visual.expectPicture(`reviews-nothing-${look}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });

  for (const { name, path, of, text } of [
    {
      name: 'first',
      path: '/reviews/skill/oncall-handover',
      of: {
        view: FIRST_WAITS,
        me: ADMIN,
        folders: withRules('support', { ...MAY_ALL, audience: 'restricted' }),
        more: { 'GET /api/artifacts/skill/oncall-handover/diff': send(FIRST_TEXT) },
      },
      text: '1 file added',
    },
    {
      name: 'too-late',
      path: '/reviews/skill/code-review',
      of: {
        view: TOO_LATE,
        me: ADMIN,
        folders: REVIEWED,
        more: { 'GET /api/artifacts/skill/code-review/diff': send(CHANGED_FILES) },
      },
      text: 'This version can no longer be approved',
    },
  ]) {
    test(`the review of a version: ${name}, ${look}`, async ({ page, visual }) => {
      await visual.open(path, { theme, width, api: world(of) });
      await shown(page, text);
      await shown(page, 'Content checks found nothing');
      await visual.expectPicture(`review-${name}-${look}`, { fullPage: true });
      await expectNoOverflow(page, PARTS);
    });
  }

  test(`a version that was replaced while it was read, ${look}`, async ({ page, visual }) => {
    let { view } = update;
    await visual.open('/reviews/skill/clickhouse-guide', {
      theme,
      width,
      api: world({
        ...update,
        more: { ...update.more, [`GET ${CLICKHOUSE}`]: (route) => send(view)(route) },
      }),
    });
    await shown(page, '1 file changed');
    await page.getByRole('textbox', { name: 'Note for Daniel Okafor' }).fill('Which tables?');
    view = {
      ...view,
      pending: {
        ...view.pending!,
        id: '00000000-0000-4000-8000-0000000000ab',
        message: 'Says when to sample, and in which tables',
        createdAt: '2026-12-25T18:12:00Z',
      },
    };
    await comeBack(page);
    await shown(page, 'Daniel Okafor sent a newer version while you were reading');
    await shown(page, '1 file changed');
    await expect(page.getByText('looks like a GitHub token')).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`review-replaced-${look}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}
