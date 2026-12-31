// What the checks of the pages about one skill or subagent share: its answers, and waiting for them.
import type { Page } from '@playwright/test';
import {
  CLEAN,
  FILE_TEXT,
  LIBRARY_SET,
  MEMBER,
  withRules,
  type CODE_REVIEW,
} from '../../apps/web/visual/data.ts';
import { expect, send, type Api } from './page.ts';

export const LIGHT = { theme: 'light', width: 1280 } as const;
export const PHONE = { theme: 'dark', width: 390 } as const;

// The page, its cards and bars, and what a long word could push out of its place.
export const PARTS =
  'html, body, #root, #root > *, #root > * > *, section, header, aside, li, [role="group"], [role="region"], [role="alert"]';

export const ENGINEERING = 'engineering';
/** The folder of most skills here, for who may only read, and for who may publish or review. */
const READ_ONLY = withRules(ENGINEERING, { canPublish: false, canReview: false });
export const AT_ONCE = withRules(ENGINEERING, { canPublish: true });
export const REVIEWED = withRules(ENGINEERING, {
  review: 'required',
  canPublish: true,
  canReview: true,
});
/** Who may not review is not told of a version that waits. */
export const SENT_FOR_REVIEW = withRules(ENGINEERING, {
  review: 'required',
  canPublish: true,
  canReview: false,
});

const NO_CHOICES = { skills: [], folders: [], hidden: [] };
const onlyAdded = (slug: string) => ({ ...NO_CHOICES, skills: [slug] });

export type Artifact = typeof CODE_REVIEW;

export interface World {
  view: Artifact;
  me?: typeof MEMBER;
  folders?: typeof READ_ONLY;
  /** What the person has added; it is what their agents get. */
  added?: string;
  more?: Api;
}

/** What the pages of one skill or subagent ask for. */
export function world({ view, me = MEMBER, folders = READ_ONLY, added, more = {} }: World): Api {
  const path = `/api/artifacts/${view.kind}/${view.slug}`;
  const set = LIBRARY_SET.filter(({ slug }) => slug === added).map((entry) =>
    Object.assign({}, entry, { required: false }),
  );
  return {
    'GET /api/auth/me': send(me),
    'GET /api/folders': send(folders),
    [`GET ${path}`]: send(view),
    [`GET ${path}/checks`]: send(CLEAN),
    [`GET ${path}/file`]: (route) => {
      const asked = new URL(route.request().url()).searchParams.get('path');
      const body = asked === view.entry?.path ? view.entry?.content : FILE_TEXT;
      return route.fulfill({ contentType: 'text/plain', body: body ?? '' });
    },
    ...(view.kind === 'skill' && {
      'GET /api/skill-set': send(set),
      'GET /api/skill-set/choices': send(added === undefined ? NO_CHOICES : onlyAdded(added)),
    }),
    ...more,
  };
}

/** Every part of the page has come. */
export const shown = async (page: Page, text: string) => {
  await expect(page.getByText(text, { exact: true }).first()).toBeVisible();
  await expect(page.getByText('Loading…')).toHaveCount(0);
  await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0);
};
