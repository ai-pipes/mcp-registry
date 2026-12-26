import { MenuIcon } from 'lucide-react';
import { useEffect, useRef, type MouseEvent, type RefObject } from 'react';
import { Link, useLocation } from 'react-router';
import { CountBadge, sectionCount, sectionsOf } from '@/app/menuSections.tsx';
import { ModeSwitch } from '@/app/ModeSwitch.tsx';
import { ariaCurrent, locate, type Mode } from '@/app/sections.ts';
import type { MenuCounts } from '@/app/useMenuCounts.ts';
import { useOpenHere } from '@/app/useOpenHere.ts';
import { Button } from '@/components/ui/button';
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const item =
  'flex items-center gap-2 rounded-4xl text-muted-foreground hover:text-foreground aria-[current]:bg-muted aria-[current]:font-medium aria-[current]:text-foreground';

/** Below 900px: the modes, the sections and their pages at once, nothing to unfold. */
export function PhoneMenu({
  mode,
  admin,
  counts,
  home,
}: {
  mode: Mode;
  admin: boolean;
  counts: MenuCounts;
  /** Beside the menu and always in sight: takes the focus when the menu's own button is hidden. */
  home: RefObject<HTMLElement | null>;
}) {
  const { pathname } = useLocation();
  const { section: openSection, page: openPage } = locate(pathname);
  const [open, setOpen] = useOpenHere();
  const close = () => setOpen(false);
  // The window has grown past the menu (a tablet was turned): its button is hidden and takes no focus.
  const outgrown = useRef(false);
  useEffect(() => {
    if (!open) return undefined;
    outgrown.current = false;
    const wide = window.matchMedia('(min-width: 900px)');
    const onChange = (e: MediaQueryListEvent) => {
      if (!e.matches) return;
      outgrown.current = true;
      setOpen(false);
    };
    wide.addEventListener('change', onChange);
    return () => wide.removeEventListener('change', onChange);
  }, [open, setOpen]);
  // At once and not when the address changes: a page with unsaved edits asks first, over the page.
  const onLinkClick = (e: MouseEvent) => {
    if (!(e.ctrlKey || e.metaKey || e.shiftKey || e.altKey)) close();
  };
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger
        render={
          <Button
            variant="ghost"
            size="icon"
            aria-label={strings.nav.openMenu}
            className="min-[900px]:hidden"
          />
        }
      >
        <MenuIcon aria-hidden />
      </SheetTrigger>
      <SheetContent
        finalFocus={() => (outgrown.current ? home.current : true)}
        className="gap-0 overflow-y-auto data-[side=right]:w-full max-sm:data-[side=right]:border-l-0"
      >
        <SheetHeader>
          <SheetTitle>{strings.nav.menu}</SheetTitle>
        </SheetHeader>
        {admin && <ModeSwitch mode={mode} onNavigate={close} className="px-[26px] pb-5" />}
        <nav aria-label={strings.nav.label} className="flex flex-col gap-1.5 px-[26px] pb-[26px]">
          {sectionsOf(mode, counts).map((section) => {
            const [first] = section.pages;
            const count = sectionCount(section, counts);
            return (
              <div key={section.id} className="flex flex-col gap-1">
                <Link
                  to={first.to}
                  onClick={onLinkClick}
                  aria-label={count?.name}
                  aria-current={ariaCurrent(pathname, first.to, section === openSection)}
                  className={cn(item, 'px-3.5 py-3 text-[1.0625rem]')}
                >
                  <section.icon aria-hidden className="size-4.5 shrink-0" />
                  {section.label}
                  {count && <CountBadge text={count.text} />}
                </Link>
                {section.pages.length > 1 &&
                  section.pages.map((page) => (
                    <Link
                      key={page.to}
                      to={page.to}
                      onClick={onLinkClick}
                      aria-current={ariaCurrent(pathname, page.to, page === openPage)}
                      className={cn(item, 'ml-9 px-3.5 py-2')}
                    >
                      {page.label}
                    </Link>
                  ))}
              </div>
            );
          })}
        </nav>
      </SheetContent>
    </Sheet>
  );
}
