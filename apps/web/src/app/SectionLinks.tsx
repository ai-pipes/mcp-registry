import { useLocation } from 'react-router';
import { ariaCurrent, locate, type Section } from '@/app/sections.ts';
import { TabLinks } from '@/components/TabLinks.tsx';

/** The pages of a section, above the open one. */
export function SectionLinks({ section }: { section: Section }) {
  const { pathname } = useLocation();
  const open = locate(pathname).page;
  return (
    <TabLinks
      label={section.label}
      links={section.pages.map((page) => ({
        to: page.to,
        label: page.label,
        current: ariaCurrent(pathname, page.to, page === open),
      }))}
    />
  );
}
