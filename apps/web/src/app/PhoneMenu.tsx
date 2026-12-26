import { MenuIcon } from 'lucide-react';
import { useState, type MouseEvent } from 'react';
import { Link, useLocation } from 'react-router';
import { ModeSwitch } from '@/app/ModeSwitch.tsx';
import { ariaCurrent, locate, SECTIONS, type Mode } from '@/app/sections.ts';
import { Button } from '@/components/ui/button';
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const item =
  'flex items-center gap-2 rounded-4xl text-muted-foreground hover:text-foreground aria-[current]:bg-muted aria-[current]:font-medium aria-[current]:text-foreground';

/** Below 900px: the modes, the sections and their pages at once, nothing to unfold. */
export function PhoneMenu({ mode, admin }: { mode: Mode; admin: boolean }) {
  const { key, pathname } = useLocation();
  const { section: openSection, page: openPage } = locate(pathname);
  // Open on one entry of the history: any other, also "back", closes the menu.
  const [openAt, setOpenAt] = useState<string | null>(null);
  const close = () => setOpenAt(null);
  // At once and not when the address changes: a page with unsaved edits asks first, over the page.
  const onLinkClick = (e: MouseEvent) => {
    if (!(e.ctrlKey || e.metaKey || e.shiftKey || e.altKey)) close();
  };
  return (
    <Sheet open={openAt === key} onOpenChange={(open) => setOpenAt(open ? key : null)}>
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
      <SheetContent className="gap-0 overflow-y-auto data-[side=right]:w-full max-sm:data-[side=right]:border-l-0">
        <SheetHeader>
          <SheetTitle>{strings.nav.menu}</SheetTitle>
        </SheetHeader>
        {admin && <ModeSwitch mode={mode} onNavigate={close} className="px-[26px] pb-5" />}
        <nav aria-label={strings.nav.label} className="flex flex-col gap-1.5 px-[26px] pb-[26px]">
          {SECTIONS.filter((s) => s.mode === mode).map((section) => {
            const [first] = section.pages;
            return (
              <div key={section.id} className="flex flex-col gap-1">
                <Link
                  to={first.to}
                  onClick={onLinkClick}
                  aria-current={ariaCurrent(pathname, first.to, section === openSection)}
                  className={cn(item, 'px-3.5 py-3 text-[1.0625rem]')}
                >
                  <section.icon aria-hidden className="size-4.5 shrink-0" />
                  {section.label}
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
