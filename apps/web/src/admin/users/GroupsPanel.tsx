import type { UserSummary } from '@mcp/contracts';
import { useId, useRef, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useGroups } from '@/api/queries.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { NARROW_PANEL_ALERT, Panel } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { groupsOf } from './people.ts';

const u = strings.users;
const t = u.groupsPanel;

/** The groups that one keeper gives. Without `known` they are of an earlier answer, or of none. */
function Names({ names, known }: { names: string[]; known: boolean }) {
  if (names.length === 0) {
    return <p className="text-muted-foreground">{known ? u.noGroups : u.groupsUnknown}</p>;
  }
  return (
    <div className="flex flex-wrap items-center gap-2">
      {names.map((name) => (
        <Badge
          key={name}
          variant="outline"
          className="h-auto min-h-6 max-w-full shrink py-0.5 wrap-anywhere whitespace-normal"
          render={<Link to={`/admin/groups?group=${encodeURIComponent(name)}`} />}
        >
          <span className="min-w-0">
            <VisibleText text={name} />
          </span>
        </Badge>
      ))}
      {!known && <span className="text-muted-foreground"> {u.maybeMoreGroups}</span>}
    </div>
  );
}

function Keeper({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="flex flex-col items-start gap-1.5">
      <h3 id={id} className="font-semibold">
        {title}
      </h3>
      {children}
    </div>
  );
}

const Hint = ({ children }: { children: string }) => (
  <p className="text-[0.8125rem] text-muted-foreground">{children}</p>
);

/** The groups of a person or a service account, by who keeps them. */
export function GroupsPanel({
  user,
  known,
  onChange,
}: {
  user: UserSummary;
  /** `user` is of the latest answer. */
  known: boolean;
  /** Changes the groups of a service account that are its own. */
  onChange?: () => void;
}) {
  const panel = useRef<HTMLElement>(null);
  const gateway = useLoaded(useGroups());
  const { own, local } = groupsOf(user, gateway.data ?? []);
  const service = user.kind === 'service';
  const managed = user.directoryManaged === true;
  let ownHint;
  if (managed) ownHint = t.upToDate;
  else if (!service && user.lastLoginAt !== null) ownHint = t.lastSignIn;
  let localHint;
  // A group of the gateway would give nothing whom the provider manages: no invitation to add it.
  if (managed) localHint = local.length > 0 ? t.noAccess : undefined;
  else if (gateway.known && local.length === 0) {
    if (service) localHint = t.addService;
    // By now the provider may manage them.
    else if (known) localHint = t.addPerson;
  }
  return (
    <Panel ref={panel} heir={panel} title={t.title}>
      <PartAlert
        part={gateway}
        failed={u.localGroupsFailed}
        stale={u.localGroupsStale}
        heir={panel}
        className={NARROW_PANEL_ALERT}
      />
      <div className="flex flex-col gap-4 px-4 pb-5 md:px-6">
        <Keeper title={service ? t.own : t.provider}>
          <Names names={own} known={known} />
          {ownHint && <Hint>{ownHint}</Hint>}
          {service && onChange && (
            <HandOverButton heir={panel} variant="outline" className="mt-1" onClick={onChange}>
              {t.change}
            </HandOverButton>
          )}
        </Keeper>
        <Keeper title={t.gateway}>
          {gateway.loading ? (
            <div role="status">
              <span className="sr-only">{strings.common.loading}</span>
              <Skeleton className="h-6 w-28" />
            </div>
          ) : (
            <Names names={local} known={gateway.known !== undefined} />
          )}
          {localHint && <Hint>{localHint}</Hint>}
        </Keeper>
      </div>
    </Panel>
  );
}
