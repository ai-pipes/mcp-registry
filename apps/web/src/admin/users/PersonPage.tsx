import type { UserSummary } from '@mcp/contracts';
import { useRef, type RefObject } from 'react';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { When } from '@/components/When.tsx';
import { focusAfterDialog } from '@/lib/focus.ts';
import { formatDateTime } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import {
  AccountNote,
  AccountPage,
  AccountPanels,
  FactsPanel,
  useAccessSwitch,
} from './AccountDetails.tsx';
import { StateLabel } from './AccountList.tsx';
import { GroupsPanel } from './GroupsPanel.tsx';
import { useUnlink } from './mutations.ts';
import { personState, refusalOf } from './people.ts';
import { ServersPanel } from './ServersPanel.tsx';
import { TokensPanel } from './TokensPanel.tsx';
import { WeekPanel } from './WeekPanel.tsx';

const t = strings.users;

/** From then on the gateway manages the person, until the provider provisions them again. */
function Unlink({ user, page }: { user: UserSummary; page: RefObject<HTMLElement | null> }) {
  const unlink = useUnlink();
  const button = useRef<HTMLButtonElement>(null);
  return (
    // Always there: the button goes with the refresh, before the question has closed.
    <ConfirmDialog
      trigger={
        user.linked === true ? (
          <HandOverButton ref={button} heir={page} size="default" variant="ghost">
            {t.unlink}
          </HandOverButton>
        ) : null
      }
      finalFocus={() => focusAfterDialog(button.current, page)}
      title={visibleText(t.unlinkTitle(user.name))}
      description={t.unlinkDescription}
      confirmLabel={t.unlinkConfirm}
      onConfirm={() => unlink.mutateAsync(user.id)}
    />
  );
}

function StateNote({ user }: { user: UserSummary }) {
  const state = personState(user);
  if (state === 'active') return null;
  const refusal = refusalOf(user);
  const { title, hint } = state === 'refused' ? refusal : t.notes[state];
  return (
    <AccountNote title={title}>
      <p>{hint}</p>
      {/* The other states are stronger, but this one would outlast them. */}
      {state !== 'refused' && user.accessSuspendedAt !== null && <p>{refusal.also}</p>}
    </AccountNote>
  );
}

function Person({
  user,
  known,
  page,
}: {
  user: UserSummary;
  known: boolean;
  page: RefObject<HTMLElement | null>;
}) {
  const { me } = useAuth();
  const { button, failure } = useAccessSwitch(user, page);
  const self = me?.userId === user.id;
  const managed = user.directoryManaged === true;
  const a = t.account;
  // An earlier answer does not say that they have none by now.
  const email = user.email ?? (known ? a.noEmail : undefined);
  return (
    <>
      <PageHeader
        title={<VisibleText text={user.name} />}
        description={
          email && (
            <span className="wrap-anywhere">
              <VisibleText text={email} />
            </span>
          )
        }
        actions={
          <>
            <StateLabel user={user} />
            <Unlink user={user} page={page} />
            {/* The server refuses it: an administrator could lock everybody out. */}
            {!self && button}
          </>
        }
      />
      {failure}
      <StateNote user={user} />
      <AccountPanels
        aside={
          <>
            <WeekPanel user={user} />
            <GroupsPanel user={user} known={known} />
            <FactsPanel
              facts={[
                [t.columns.role, t.roles[user.role]],
                [t.managedBy, managed ? a.managedByProvider : t.managers.gateway],
                [
                  t.columns.lastLogin,
                  user.lastLoginAt ? (
                    <time dateTime={user.lastLoginAt}>{formatDateTime(user.lastLoginAt)}</time>
                  ) : known ? (
                    t.never
                  ) : (
                    t.groupsUnknown
                  ),
                ],
                [a.firstSeen, <When key="seen" iso={user.createdAt} />],
                [
                  t.subTitle,
                  <span key="sub" className="font-mono">
                    <VisibleText text={user.sub} />
                  </span>,
                ],
              ]}
            >
              {self && <p className="text-muted-foreground">{managed ? a.selfManaged : a.self}</p>}
            </FactsPanel>
          </>
        }
      >
        <ServersPanel user={user} known={known} />
        <TokensPanel user={user} known={known} />
      </AccountPanels>
    </>
  );
}

/** `/admin/users/:id`: what one person can use and why, their tokens, and the end of their access. */
export function PersonPage() {
  return (
    <AccountPage kind="person">
      {(user, known, page) => <Person user={user} known={known} page={page} />}
    </AccountPage>
  );
}
