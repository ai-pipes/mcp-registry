import { isValidElement } from 'react';
import type { RouteObject } from 'react-router';
import { describe, expect, it } from 'vite-plus/test';
import { Layout } from './Layout.tsx';
import { routes } from './routes.tsx';
import { locate, MODE_HOME, SECTIONS, type Mode, type SectionId } from './sections.ts';

/** Address, mode, section and the link of the page that is highlighted. */
const ADDRESSES: [string, Mode, SectionId | undefined, string | undefined][] = [
  ['/catalog', 'work', 'tools', '/catalog'],
  ['/connections', 'work', 'tools', '/connections'],
  ['/skills', 'work', 'library', '/skills'],
  ['/skills/new', 'work', 'library', '/skills'],
  ['/skills/pdf', 'work', 'library', '/skills'],
  ['/skills/pdf/edit', 'work', 'library', '/skills'],
  ['/skills/pdf/history', 'work', 'library', '/skills'],
  ['/skills/pdf/diff', 'work', 'library', '/skills'],
  ['/subagents', 'work', 'library', '/subagents'],
  ['/subagents/new', 'work', 'library', '/subagents'],
  ['/subagents/qa', 'work', 'library', '/subagents'],
  ['/subagents/qa/edit', 'work', 'library', '/subagents'],
  ['/subagents/qa/history', 'work', 'library', '/subagents'],
  ['/subagents/qa/diff', 'work', 'library', '/subagents'],
  ['/folders', 'work', 'library', '/folders'],
  ['/admin/folders/new', 'work', 'library', '/folders'],
  ['/admin/folders/team', 'work', 'library', '/folders'],
  ['/my-skills', 'work', 'library', '/my-skills'],
  ['/reviews', 'work', 'reviews', '/reviews'],
  ['/reviews/skill/pdf', 'work', 'reviews', '/reviews'],
  ['/tokens', 'work', 'agents', '/tokens'],
  ['/admin/servers', 'manage', 'servers', '/admin/servers'],
  ['/admin/servers/new', 'manage', 'servers', '/admin/servers'],
  ['/admin/servers/gitlab', 'manage', 'servers', '/admin/servers'],
  ['/admin/users', 'manage', 'people', '/admin/users'],
  ['/admin/service-accounts/1', 'manage', 'people', '/admin/users'],
  ['/admin/groups', 'manage', 'people', '/admin/groups'],
  ['/admin/baselines', 'manage', 'teamSkills', '/admin/baselines'],
  ['/admin/calls', 'manage', 'activity', '/admin/calls'],
  ['/admin/audit', 'manage', 'activity', '/admin/audit'],
  ['/', 'work', undefined, undefined],
  ['/nope', 'work', undefined, undefined],
  ['/skillsx', 'work', undefined, undefined],
  ['/adminx', 'work', undefined, undefined],
  ['/admin', 'manage', undefined, undefined],
  ['/admin/nope', 'manage', undefined, undefined],
];

/** Full paths of the pages drawn inside the `Layout`, read from the real route tree. */
function pagesUnderLayout(tree: RouteObject[], base = '', inside = false): string[] {
  return tree.flatMap((route) => {
    const path = route.path ? `${base}/${route.path}` : base;
    const framed = inside || (isValidElement(route.element) && route.element.type === Layout);
    if (route.children) return pagesUnderLayout(route.children, path, framed);
    return framed && !route.index && route.path !== '*' ? [path] : [];
  });
}

describe('locate', () => {
  it.each(ADDRESSES)('%s', (pathname, mode, section, page) => {
    const found = locate(pathname);
    expect([found.mode, found.section?.id, found.page?.to]).toEqual([mode, section, page]);
  });

  // A page added without a section would be open with nothing highlighted in the menu.
  it('finds a section for every page of the routes', () => {
    const pages = pagesUnderLayout(routes);
    expect(pages).toContain('/catalog');
    expect(pages).toContain('/admin/audit');
    expect(pages.filter((path) => !locate(path).section)).toEqual([]);
  });
});

describe('sections', () => {
  it('names the modes and the sections in the order of the menu', () => {
    expect(SECTIONS.map((s) => [s.mode, s.label, s.pages.map((p) => p.label)])).toEqual([
      ['work', 'Tools', ['Catalog', 'Connections']],
      ['work', 'Library', ['Skills', 'Subagents', 'Folders', 'My skills']],
      ['work', 'Reviews', ['Reviews']],
      ['work', 'My agents', ['Tokens']],
      ['manage', 'Servers', ['Servers']],
      ['manage', 'People', ['Users', 'Groups']],
      ['manage', 'Team skills', ['Baselines']],
      ['manage', 'Activity', ['Call log', 'Audit']],
    ]);
  });

  it('opens a mode on a page of that mode', () => {
    expect(MODE_HOME).toEqual({ work: '/catalog', manage: '/admin/servers' });
    expect(locate(MODE_HOME.work).mode).toBe('work');
    expect(locate(MODE_HOME.manage).mode).toBe('manage');
  });
});
