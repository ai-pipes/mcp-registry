import { SYNC_NEEDS_CONNECTION, type ServerView } from '@mcp/contracts';
import { MinusIcon, XIcon } from 'lucide-react';
import { Fragment, type ReactNode, type RefObject } from 'react';
import { isAnswerLost, isApiError } from '@/api/errors.ts';
import { Bar } from '@/components/Bar.tsx';
import { describeError, ErrorAlert } from '@/components/ErrorAlert.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { buttonVariants } from '@/components/ui/button';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { useSetStatus, type UpdateFailure } from './serverActions.ts';
import { SyncTime } from './ServerHead.tsx';
import { serverPath, serverState } from './serverList.ts';
import { failureRemedy, isPersonal } from './updateFailure.ts';

const t = strings.servers.page;
const { keepsTools, hasNoTools } = strings.overview.problems;

type Heir = RefObject<HTMLElement | null>;

const sentence = (text: string) => (/[.!?…]$/.test(text) ? text : `${text}.`);

function OffBar({ slug, heir }: { slug: string; heir: Heir }) {
  const { mutate, isPending, error } = useSetStatus(slug);
  return (
    <>
      <Bar
        tone="info"
        icon={MinusIcon}
        title={t.isOff}
        actions={
          <HandOverButton
            heir={heir}
            disabled={isPending}
            focusableWhenDisabled
            onClick={() => mutate('active')}
          >
            {t.turnOn}
          </HandOverButton>
        }
      >
        {t.isOffHint}
      </Bar>
      {error && <ErrorAlert title={t.turnOnFailed} error={error} />}
    </>
  );
}

interface ServerBarsProps {
  server: ServerView;
  /** The server, when it is not out of date. */
  known: ServerView | undefined;
  /** The one the server has not told of. */
  failure: UpdateFailure | null;
  updating: boolean;
  /** A typed key is being saved: a server without one is then no news. */
  savingKey: boolean;
  /** The settings are open: a link to them would lead nowhere. */
  inSettings: boolean;
  onUpdate: () => void;
  /** Takes the focus of a button that goes with its bar. */
  heir: Heir;
}

/** What to know about the state of a server and what to do about it: one bar, or none. */
export function ServerBars({
  server,
  known,
  failure,
  updating,
  savingKey,
  inSettings,
  onUpdate,
  heir,
}: ServerBarsProps) {
  const { slug, name, auth, status, lastSyncAt, lastSyncError } = server;
  if (status !== 'active') return <OffBar slug={slug} heir={heir} />;
  const text = failure ? describeError(failure.error) : lastSyncError;
  const needsKey =
    serverState(server) === 'needsKey' && (!failure || text === 'The server secret is not set');

  if (needsKey && savingKey) return null;

  // Another way of signing in may have been chosen since: then there is nowhere to sign in.
  const needsSignIn =
    text === SYNC_NEEDS_CONNECTION ||
    (failure && isApiError(failure.error) && failure.error.code === 'needs_connection');
  const agents = known && (known.toolCount > 0 ? keepsTools : hasNoTools);
  const signIn = (
    <HandOverLink
      heir={heir}
      to={`/catalog?q=${encodeURIComponent(slug)}`}
      className={buttonVariants({ size: 'sm' })}
    >
      {t.signInOnTools}
    </HandOverLink>
  );
  const actions = {
    signIn,
    settings: !inSettings && (
      <HandOverLink
        heir={heir}
        to={serverPath(slug, 'settings')}
        className={buttonVariants({ variant: 'outline', size: 'sm' })}
      >
        {t.openSettings}
      </HandOverLink>
    ),
    retry: (
      <HandOverButton
        heir={heir}
        variant="outline"
        disabled={updating}
        focusableWhenDisabled
        onClick={onUpdate}
      >
        {strings.common.tryAgain}
      </HandOverButton>
    ),
  };
  let bar: ReactNode;
  if (needsKey) {
    bar = (
      <Bar tone="destructive" icon={XIcon} title={t.needsKey} actions={actions.settings}>
        <Fragment key={failure?.n}>{t.needsKeyHint}</Fragment>
      </Bar>
    );
  } else if (!text) {
    return null;
  } else if (needsSignIn && isPersonal(auth.kind)) {
    bar = (
      <Bar title={visibleText(t.signInTitle(name))} actions={signIn}>
        <Fragment key={failure?.n}>
          {t.signInHint[auth.kind]} {agents}
        </Fragment>
      </Bar>
    );
  } else {
    bar = (
      <Bar
        tone="destructive"
        icon={XIcon}
        title={failure && isAnswerLost(failure.error) ? t.updateNotConfirmed : t.updateFailed}
        actions={actions[failureRemedy(text, auth.kind)]}
      >
        {/* Put in anew with each failure, or a screen reader says nothing about one more of them. */}
        <Fragment key={failure?.n}>
          <VisibleText text={sentence(text)} />{' '}
          {!failure && lastSyncAt && (
            <>
              {t.tried} <SyncTime iso={lastSyncAt} />.{' '}
            </>
          )}
          {agents}
        </Fragment>
      </Bar>
    );
  }
  return <div role="alert">{bar}</div>;
}
