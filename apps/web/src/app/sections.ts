/**
 * What the menu holds: two modes, their sections and the pages of each. Which of them is
 * highlighted follows from the address alone; nothing is stored.
 */
import {
  ActivityIcon,
  BotIcon,
  ClipboardCheckIcon,
  GaugeIcon,
  HouseIcon,
  LayersIcon,
  LibraryIcon,
  ServerIcon,
  UsersIcon,
  WrenchIcon,
  type LucideIcon,
} from 'lucide-react';
import { strings } from '@/strings.ts';

export type Mode = 'work' | 'manage';

export interface SectionPage {
  to: string;
  label: string;
  /** Beginnings of the addresses that belong to the page, matched by whole segments. */
  under: readonly string[];
}

export type SectionId =
  | 'home'
  | 'tools'
  | 'library'
  | 'reviews'
  | 'agents'
  | 'overview'
  | 'servers'
  | 'people'
  | 'teamSkills'
  | 'activity';

export interface Section {
  id: SectionId;
  mode: Mode;
  label: string;
  icon: LucideIcon;
  /** The first page is where the section leads. */
  pages: readonly [SectionPage, ...SectionPage[]];
}

/** A page that owns its own address and everything below it, plus `more`; the start of a mode owns itself only. */
function page(to: string, label: string, ...more: string[]): SectionPage {
  return { to, label, under: [to, ...more] };
}

const { nav } = strings;

export const SECTIONS: readonly Section[] = [
  {
    id: 'home',
    mode: 'work',
    label: nav.home,
    icon: HouseIcon,
    pages: [page('/', nav.home)],
  },
  {
    id: 'tools',
    mode: 'work',
    label: nav.tools,
    icon: WrenchIcon,
    // The old address of the sign-ins leads there.
    pages: [page('/catalog', nav.tools, '/connections')],
  },
  {
    id: 'library',
    mode: 'work',
    label: nav.library,
    icon: LibraryIcon,
    pages: [
      page('/skills', nav.skills),
      page('/subagents', nav.subagents),
      // Folders are edited at an admin address and stay part of the library.
      page('/folders', nav.folders, '/admin/folders'),
      page('/my-skills', nav.mySkills),
    ],
  },
  {
    id: 'reviews',
    mode: 'work',
    label: nav.reviews,
    icon: ClipboardCheckIcon,
    pages: [page('/reviews', nav.reviews)],
  },
  {
    id: 'agents',
    mode: 'work',
    label: nav.agents,
    icon: BotIcon,
    pages: [page('/tokens', nav.agents)],
  },
  {
    id: 'overview',
    mode: 'manage',
    label: nav.overview,
    icon: GaugeIcon,
    pages: [page('/admin', nav.overview)],
  },
  {
    id: 'servers',
    mode: 'manage',
    label: nav.servers,
    icon: ServerIcon,
    pages: [page('/admin/servers', nav.servers)],
  },
  {
    id: 'people',
    mode: 'manage',
    label: nav.people,
    icon: UsersIcon,
    pages: [
      page('/admin/users', nav.users),
      page('/admin/service-accounts', nav.serviceAccounts),
      page('/admin/groups', nav.groups),
    ],
  },
  {
    id: 'teamSkills',
    mode: 'manage',
    label: nav.teamSkills,
    icon: LayersIcon,
    pages: [page('/admin/baselines', nav.teamSkills)],
  },
  {
    id: 'activity',
    mode: 'manage',
    label: nav.activity,
    icon: ActivityIcon,
    pages: [page('/admin/calls', nav.calls), page('/admin/audit', nav.audit)],
  },
];

/** The page each mode opens on. */
export const MODE_HOME: Record<Mode, string> = { work: '/', manage: '/admin' };

/** The address as the router compares it: in any case, with or without a slash at the end. */
function normalize(pathname: string): string {
  return pathname.toLowerCase().replace(/\/+$/, '') || '/';
}

const isWithin = (pathname: string, beginning: string) =>
  pathname === beginning || pathname.startsWith(`${beginning}/`);

const STARTS: readonly string[] = Object.values(MODE_HOME);

/** All pages of a mode are below its start, which therefore stands for its own address only. */
const owns = (beginning: string, pathname: string) =>
  STARTS.includes(beginning) ? pathname === beginning : isWithin(pathname, beginning);

/** The mode, section and page of an address; an unknown one has a mode only. */
export function locate(address: string): { mode: Mode; section?: Section; page?: SectionPage } {
  const pathname = normalize(address);
  for (const section of SECTIONS) {
    const found = section.pages.find((p) => p.under.some((u) => owns(u, pathname)));
    if (found) return { mode: section.mode, section, page: found };
  }
  return { mode: isWithin(pathname, '/admin') ? 'manage' : 'work' };
}

/** `aria-current` of a highlighted link: `page` only when it leads to the very address that is open. */
export function ariaCurrent(
  pathname: string,
  to: string,
  highlighted: boolean,
): 'page' | 'true' | undefined {
  if (!highlighted) return undefined;
  return normalize(pathname) === to ? 'page' : 'true';
}
