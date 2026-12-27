import type { RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { strings } from '@/strings.ts';
import type { Service } from '@/tools/services.ts';
import { signInTexts } from '@/tools/signIn.ts';

const t = strings.home.unconnected;

/** The services the person never signed in to: an offer in one line, not something that waits. */
export function Unconnected({
  services,
  page,
  onSignIn,
}: {
  services: Service[];
  /** Takes the focus of what goes. */
  page: RefObject<HTMLElement | null>;
  onSignIn: (service: Service) => void;
}) {
  const [first] = services;
  if (!first) return null;
  const small = { variant: 'outline', size: 'sm' } as const;
  return (
    <div className="flex items-center justify-between gap-x-3.5 px-1">
      <p className="min-w-0 wrap-anywhere text-muted-foreground">
        <VisibleText
          text={
            services.length === 1 ? t.one(first.name) : t.many(services.map(({ name }) => name))
          }
        />
      </p>
      {services.length === 1 ? (
        <HandOverButton heir={page} {...small} onClick={() => onSignIn(first)}>
          <VisibleText text={signInTexts(first).aria} />
        </HandOverButton>
      ) : (
        <HandOverLink heir={page} to="/catalog?show=need" className={buttonVariants(small)}>
          {t.see}
        </HandOverLink>
      )}
    </div>
  );
}
