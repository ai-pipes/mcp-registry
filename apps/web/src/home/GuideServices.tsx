import type { RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { Monogram } from '@/components/Monogram.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { strings } from '@/strings.ts';
import type { Service } from '@/tools/services.ts';
import { signInTexts } from '@/tools/signIn.ts';
import type { ServiceList } from './guideServiceList.ts';

const g = strings.home.guide;
const t = g.services;

const nameOf = ({ name }: Service) => name;
const NOTE = 'text-[0.8125rem] text-muted-foreground wrap-anywhere';

function Row({
  service,
  holding,
  why,
  heir,
  onSignIn,
}: {
  service: Service;
  holding: boolean;
  why: string | undefined;
  heir: RefObject<HTMLElement | null>;
  onSignIn: (service: Service) => void;
}) {
  const { name, description, state } = service;
  const { label, aria } = signInTexts(service);
  return (
    <li className="flex items-center gap-3.5 border-t px-4 py-3 first:border-t-0">
      <Monogram name={name} />
      <div className="min-w-0 flex-1 wrap-anywhere">
        <p className="font-semibold">
          <VisibleText text={name} />
        </p>
        <p className="line-clamp-2 text-[0.8125rem] text-muted-foreground">
          <VisibleText text={description} />
        </p>
      </div>
      {state === 'ready' ? (
        <StatusLabel tone="success">{strings.catalog.states.ready}</StatusLabel>
      ) : (
        <HandOverButton
          heir={heir}
          variant="outline"
          aria-label={aria}
          disabled={holding}
          focusableWhenDisabled
          aria-describedby={why}
          onClick={() => onSignIn(service)}
        >
          {label}
        </HandOverButton>
      )}
    </li>
  );
}

/** Step 2: the services that ask for a sign-in, and what works without one. */
export function GuideServices({
  list: { rows, waiting, more, alsoConnected, free },
  known,
  holding,
  why,
  empty,
  signedIn,
  body,
  onSignIn,
  onNext,
}: {
  list: ServiceList;
  /** Whether all of it comes from answers that are not out of date. */
  known: boolean;
  /** A new token would be lost with the page, which a sign-in and a link leave. */
  holding: boolean;
  /** The id of the text that says so. */
  why: string | undefined;
  /** No service is open to the person. */
  empty: boolean;
  /** The person is signed in to a service, or has nowhere to sign in to. */
  signedIn: boolean;
  /** Takes the focus of what goes from the step. */
  body: RefObject<HTMLDivElement | null>;
  onSignIn: (service: Service) => void;
  onNext: () => void;
}) {
  return (
    <>
      {waiting && <p>{t.hint}</p>}
      {!waiting && known && <p>{empty ? t.noServices : t.nothing}</p>}
      {rows.length > 0 && (
        <ul
          role="list"
          aria-label={t.title}
          className="self-stretch overflow-hidden rounded-lg border"
        >
          {rows.map((service) => (
            <Row
              key={service.slug}
              service={service}
              holding={holding}
              why={why}
              heir={body}
              onSignIn={onSignIn}
            />
          ))}
        </ul>
      )}
      {more > 0 && (
        <div className="flex flex-wrap items-center gap-x-3.5 gap-y-2">
          <p className={NOTE}>{t.more(more)}</p>
          {!holding && (
            <HandOverLink
              heir={body}
              to="/catalog?show=need"
              className={buttonVariants({ variant: 'outline', size: 'sm' })}
            >
              {strings.home.unconnected.see}
            </HandOverLink>
          )}
        </div>
      )}
      {alsoConnected.length > 0 && (
        <p className={NOTE}>
          <VisibleText text={t.alsoConnected(alsoConnected.map(nameOf))} />
        </p>
      )}
      {free.length > 0 && (
        <p className={NOTE}>
          <VisibleText text={t.free(free.map(nameOf))} />
        </p>
      )}
      <HandOverButton
        size="default"
        variant={signedIn ? 'default' : 'outline'}
        heir={body}
        onClick={onNext}
      >
        {signedIn ? g.next : t.skip}
      </HandOverButton>
    </>
  );
}
