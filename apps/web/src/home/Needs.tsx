import type { CatalogServer, ConnectionSummary, ReviewItem, TokenSummary } from '@mcp/contracts';
import { ClipboardCheckIcon, TriangleAlertIcon } from 'lucide-react';
import { useRef, type RefObject } from 'react';
import { reviewUrl } from '@/artifacts/kinds.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { CARD, PanelFoot, PanelTask, Part } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDay, formatShortDateTime } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { authorOf } from '@/artifacts/author.ts';
import { strings } from '@/strings.ts';
import { daysLeft } from '@/tokens/lifetime.ts';
import type { Service } from '@/tools/services.ts';
import { signInTexts } from '@/tools/signIn.ts';
import type { Need } from './overview.ts';

const t = strings.home.needs;

/** Tokens and reviews listed, of each. */
const SHOWN = 5;

const SMALL_LINK = buttonVariants({ variant: 'outline', size: 'sm' });

const WARNING = <TriangleAlertIcon aria-hidden className="size-4.5 shrink-0 text-warning" />;

function Gateway({ count, heir }: { count: number; heir: RefObject<HTMLElement | null> }) {
  return (
    <PanelTask
      icon={WARNING}
      title={strings.overview.headings.problems(count)}
      hint={t.gatewayHint(count)}
      action={
        <HandOverLink heir={heir} to="/admin" className={SMALL_LINK}>
          {t.openOverview}
        </HandOverLink>
      }
    />
  );
}

function SignIn({
  service,
  heir,
  onSignIn,
}: {
  service: Service;
  heir: RefObject<HTMLElement | null>;
  onSignIn: (service: Service) => void;
}) {
  const { label, aria } = signInTexts(service);
  return (
    <PanelTask
      icon={WARNING}
      title={strings.connections.dialog.signInAgainTitle(service.name)}
      hint={t.signInHint}
      action={
        <HandOverButton heir={heir} aria-label={aria} onClick={() => onSignIn(service)}>
          {label}
        </HandOverButton>
      }
    />
  );
}

function ExpiringToken({
  token,
  now,
  heir,
  onRenew,
}: {
  token: TokenSummary;
  now: Date;
  heir: RefObject<HTMLElement | null>;
  onRenew: (token: TokenSummary) => void;
}) {
  return (
    <PanelTask
      icon={WARNING}
      title={t.token(token.name, daysLeft(token.expiresAt, now))}
      hint={(token.lastUsedAt === null ? t.unusedTokenHint : t.tokenHint)(
        formatDay(token.expiresAt),
      )}
      action={
        <HandOverButton
          heir={heir}
          variant="outline"
          aria-label={t.renewAria(visibleText(token.name))}
          onClick={() => onRenew(token)}
        >
          {t.renew}
        </HandOverButton>
      }
    />
  );
}

function Review({
  review: { artifact, pending },
  heir,
}: {
  review: ReviewItem;
  heir: RefObject<HTMLElement | null>;
}) {
  const title = t.reviewOf(artifact.name || artifact.slug);
  const made = t.reviewHint(authorOf(pending), formatShortDateTime(pending.createdAt));
  return (
    <PanelTask
      icon={<ClipboardCheckIcon aria-hidden className="size-4.5 shrink-0 text-muted-foreground" />}
      title={title}
      hint={
        <span className="line-clamp-2">
          <VisibleText text={pending.message ? `${made}. ${pending.message}` : made} />
        </span>
      }
      action={
        <HandOverLink
          heir={heir}
          to={reviewUrl(artifact.kind, artifact.slug)}
          aria-label={visibleText(title)}
          className={SMALL_LINK}
        >
          {t.review}
        </HandOverLink>
      }
    />
  );
}

/**
 * What only the person can do, and what of it could not be loaded. The tokens' own failure is told
 * beside the agents. Nothing is shown while there is nothing of both.
 */
export function Needs({
  needs,
  now,
  gateway,
  catalog,
  connections,
  reviews,
  page,
  onSignIn,
  onRenew,
}: {
  /** Of the answers there are, if need be earlier ones. */
  needs: Need[];
  now: Date;
  gateway: Omit<Loaded<number>, 'updatedAt'>;
  catalog: Loaded<CatalogServer[]>;
  connections: Loaded<ConnectionSummary[]>;
  reviews: Loaded<ReviewItem[]>;
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
  /** Both open a dialog outside of this part, which may go while the dialog is open. */
  onSignIn: (service: Service) => void;
  onRenew: (token: TokenSummary) => void;
}) {
  const part = useRef<HTMLElement>(null);
  const problems = needs.find((n) => n.kind === 'gateway');
  const services = needs.flatMap((n) => (n.kind === 'signIn' ? [n.service] : []));
  const tokens = needs.flatMap((n) => (n.kind === 'token' ? [n.token] : []));
  const waiting = needs.flatMap((n) => (n.kind === 'review' ? [n.review] : []));

  const failed = gateway.failure ?? catalog.failure ?? connections.failure ?? reviews.failure;
  if (needs.length === 0 && !failed) return null;
  return (
    <Part ref={part} heir={page} aria-label={t.title} className="flex flex-col gap-4">
      {/* Never "out of date": without a new answer there is no line. */}
      <PartAlert part={gateway} failed={t.gatewayFailed} stale={t.gatewayFailed} heir={part} />
      <PartAlert part={catalog} failed={t.servicesFailed} stale={t.servicesStale} heir={part} />
      <PartAlert
        part={connections}
        failed={strings.catalog.signInsFailed}
        stale={strings.catalog.signInsStale}
        heir={part}
      />
      <PartAlert
        // An old empty answer shows nothing that could be out of date.
        part={waiting.length > 0 ? reviews : { ...reviews, data: undefined }}
        failed={t.reviewsFailed}
        stale={t.reviewsStale}
        heir={part}
      />
      {needs.length > 0 && (
        <div className={CARD}>
          <ul role="list">
            {problems && <Gateway count={problems.count} heir={part} />}
            {services.map((service) => (
              <SignIn key={service.slug} service={service} heir={part} onSignIn={onSignIn} />
            ))}
            {tokens.slice(0, SHOWN).map((token) => (
              <ExpiringToken key={token.id} token={token} now={now} heir={part} onRenew={onRenew} />
            ))}
            {waiting.slice(0, SHOWN).map((review) => (
              <Review key={review.pending.id} review={review} heir={part} />
            ))}
          </ul>
          {(tokens.length > SHOWN || waiting.length > SHOWN) && (
            <PanelFoot>
              {tokens.length > SHOWN && (
                <HandOverLink heir={part} to="/tokens" className={SMALL_LINK}>
                  {t.allTokens}
                </HandOverLink>
              )}
              {waiting.length > SHOWN && (
                <HandOverLink heir={part} to="/reviews" className={SMALL_LINK}>
                  {t.allReviews}
                </HandOverLink>
              )}
            </PanelFoot>
          )}
        </div>
      )}
    </Part>
  );
}
