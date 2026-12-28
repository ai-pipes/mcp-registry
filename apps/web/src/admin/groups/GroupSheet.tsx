import type { LocalGroup, ServerView, UserSummary } from '@mcp/contracts';
import { useId, useRef, useState, type FormEvent, type ReactNode, type RefObject } from 'react';
import { Link } from 'react-router';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { personPath } from '@/admin/users/people.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { NARROW_ALERT } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useHandOverFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { paginate } from '@/lib/listState.ts';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import type { Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import type { GroupRow } from './groupRows.ts';
import { refusedMembers, useDeleteGroup, useSavingMembers, useSetMembers } from './mutations.ts';

const t = strings.groups;
const u = strings.users;

const MEMBERS_PAGE = 10;

/** What the page is made of. Each may fail alone. */
export interface GroupSources {
  users: Loaded<UserSummary[]>;
  local: Loaded<LocalGroup[]>;
  servers: Loaded<ServerView[]>;
}

type Heir = RefObject<HTMLElement | null>;

export function GroupAlerts({
  sources: { users, local, servers },
  heir,
  className = '',
}: {
  sources: GroupSources;
  heir: Heir;
  className?: string;
}) {
  const place = { heir, className };
  return (
    <>
      <PartAlert part={users} failed={t.usersFailed} stale={t.usersStale} {...place} />
      <PartAlert part={local} failed={u.localGroupsFailed} stale={u.localGroupsStale} {...place} />
      <PartAlert part={servers} failed={t.serversFailed} stale={t.serversStale} {...place} />
    </>
  );
}

const Hint = ({ children, id }: { children: string; id?: string }) => (
  <p id={id} className="text-[0.8125rem] text-muted-foreground">
    {children}
  </p>
);

function Part({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="flex flex-col gap-1.5">
      <h3 id={id} className="font-semibold">
        {title}
      </h3>
      {children}
    </div>
  );
}

function NamedBy({ group, servers }: { group: GroupRow; servers: GroupSources['servers'] }) {
  if (servers.loading) {
    return (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-6 w-40" />
      </div>
    );
  }
  const known = servers.known !== undefined;
  if (group.servers.length === 0) {
    return <p className="text-muted-foreground">{known ? t.noServer : u.groupsUnknown}</p>;
  }
  return (
    <p className="wrap-anywhere">
      {group.servers.map(({ slug, name }, i) => (
        <span key={slug}>
          {i > 0 && ', '}
          <Link
            to={`/admin/servers/${encodeURIComponent(slug)}`}
            title={slug}
            className="underline underline-offset-4"
          >
            <VisibleText text={name} />
          </Link>
        </span>
      ))}
      {!known && <span className="text-muted-foreground"> {u.maybeMoreGroups}</span>}
    </p>
  );
}

/** Who has a group that the gateway does not keep: it is changed elsewhere. */
function KnownMembers({ group: { keeper, members } }: { group: GroupRow }) {
  const [page, setPage] = useState(1);
  const { rows, ...paged } = paginate(members, page, MEMBERS_PAGE);
  return (
    <Part title={t.columns.members}>
      {keeper === 'provider' && <Hint>{t.fromProvider}</Hint>}
      {members.some(({ kind }) => kind === 'service') && <Hint>{t.ofAccounts}</Hint>}
      <ul>
        {rows.map((member) => (
          <li key={member.id} className="border-b py-2.5 wrap-anywhere">
            <Link
              to={personPath(member)}
              className="font-semibold underline-offset-4 hover:underline"
            >
              <VisibleText text={member.name} />
            </Link>
            {member.kind === 'service' && (
              <div className="text-[0.8125rem] text-muted-foreground">{t.serviceAccount}</div>
            )}
          </li>
        ))}
      </ul>
      <div className="pt-1.5">
        <ListPager {...paged} noun={t.memberNoun} onPage={setPage} label={t.memberPages} />
      </div>
    </Part>
  );
}

function DeleteGroup({
  id,
  group,
  servers,
  open,
  disabled,
  onDeleted,
}: {
  id: string;
  group: GroupRow;
  servers: GroupSources['servers'];
  /** The panel is open: it shows what fails. */
  open: boolean;
  disabled: boolean;
  onDeleted: () => void;
}) {
  const remove = useDeleteGroup(group, open);
  const known = servers.known !== undefined;
  const names = group.servers.map(({ name }) => visibleText(name));
  let named: string = known ? t.deleteNoServer : t.deleteServersUnknown;
  if (names.length > 0) named = t.deleteServers(names, known);
  return (
    <ConfirmDialog
      trigger={
        <Button type="button" variant="ghost" className="text-destructive" disabled={disabled}>
          {t.deleteGroup}
        </Button>
      }
      title={visibleText(t.deleteTitle(group.name))}
      description={[t.deleteDescription, named, t.deleteMore].map((text) => (
        <span key={text} className="block wrap-anywhere not-first:mt-2">
          {text}
        </span>
      ))}
      confirmLabel={t.delete}
      destructive
      onConfirm={() => remove.mutateAsync(id).then(onDeleted)}
    />
  );
}

/** The members of a group of the gateway, edited as a whole list. */
function MembersForm({
  id,
  group,
  sources: { users, servers },
  open,
  heir,
  onClose,
}: {
  id: string;
  group: GroupRow;
  sources: GroupSources;
  /** The panel is open: it shows what fails. */
  open: boolean;
  /** Takes the focus when the group goes with a refresh. */
  heir: Heir;
  onClose: () => void;
}) {
  const field = useId();
  const hintId = `${field}-hint`;
  const errorId = `${field}-error`;
  // Null until something is picked. Until then the latest members show and nothing is saved: a save
  // could undo what another administrator has changed. Afterwards a refresh does not undo the pick.
  const [edited, setEdited] = useState<string[] | null>(null);
  const members = edited ?? group.members.map((m) => m.id);
  const save = useSetMembers(id, group, open);
  // Also a save sent before the panel was closed by Back and opened again.
  const saving = useSavingMembers(id);
  const refused = refusedMembers(save.error);
  const guard = useLeaveGuard({ dirty: edited !== null, doneRef: useRef(false) });
  const form = useRef<HTMLFormElement>(null);
  useHandOverFocus(form, heir);

  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate(members, { onSuccess: onClose });
  }

  return (
    <form ref={form} className="flex flex-col gap-6" noValidate onSubmit={submit}>
      {/* A long name wraps in its chip, or it would push the panel wider than a phone. */}
      <div className="flex flex-col gap-1.5 **:data-[slot=combobox-chip]:h-auto **:data-[slot=combobox-chip]:min-h-6 **:data-[slot=combobox-chip]:max-w-full **:data-[slot=combobox-chip]:wrap-anywhere **:data-[slot=combobox-chip]:whitespace-normal">
        <Label htmlFor={field} className="text-[0.9375rem] font-semibold">
          {t.members}
        </Label>
        <PeoplePicker
          id={field}
          value={members}
          onChange={setEdited}
          members={group.members}
          showHidden
          noMatch={users.known ? undefined : t.notEverybody}
          invalid={refused === undefined ? undefined : true}
          describedBy={refused === undefined ? hintId : `${errorId} ${hintId}`}
        />
        {refused !== undefined && (
          <p id={errorId} className="text-sm text-destructive">
            {refused}
          </p>
        )}
        <Hint id={hintId}>{t.managedMembers}</Hint>
      </div>
      {save.isError && refused === undefined && <ErrorAlert error={save.error} />}
      <div className="flex flex-wrap items-center gap-2.5">
        <DeleteGroup
          id={id}
          group={group}
          servers={servers}
          open={open}
          disabled={saving}
          onDeleted={onClose}
        />
        <div className="ml-auto flex flex-wrap gap-2.5">
          <Button type="button" variant="outline" disabled={saving} onClick={onClose}>
            {strings.confirm.cancel}
          </Button>
          <Button type="submit" disabled={edited === null || saving}>
            {saving ? t.savingMembers : t.saveMembers}
          </Button>
        </div>
      </div>
      {guard}
    </form>
  );
}

/** One group: which servers name it and who is in it. */
export function GroupSheet({
  name,
  rows,
  sources,
  finalFocus,
  onClose,
}: {
  /** Of the group in the address, which may not exist; empty while the panel is closed. */
  name: string;
  rows: GroupRow[];
  sources: GroupSources;
  finalFocus: (name: string) => HTMLElement | boolean;
  onClose: (name: string) => void;
}) {
  const open = name !== '';
  // The panel keeps its group while it goes.
  const [shown, setShown] = useState(name);
  if (open && shown !== name) setShown(name);
  const region = useRef<HTMLDivElement>(null);
  const { users, local, servers } = sources;
  const group = rows.find((row) => row.name === shown);
  const saving = useSavingMembers(group?.id);
  const close = () => onClose(shown);

  let body = null;
  if (group) {
    body = (
      <>
        <Part title={t.columns.servers}>
          <NamedBy group={group} servers={servers} />
        </Part>
        {group.id === undefined ? (
          <KnownMembers key={shown} group={group} />
        ) : (
          <MembersForm
            key={group.id}
            id={group.id}
            group={group}
            sources={sources}
            open={open}
            heir={region}
            onClose={close}
          />
        )}
      </>
    );
  } else if (open) {
    if ([users, local].some((part) => part.loading || (part.known && part.retry.retrying))) {
      // The lists may be of before the group was there.
      body = (
        <div role="status">
          <span className="sr-only">{strings.common.loading}</span>
          <Skeleton className="h-28 w-full" />
        </div>
      );
    } else if (users.known && local.known) {
      body = <EmptyState title={t.notFound} description={t.notFoundHint} />;
    } else {
      body = <EmptyState title={t.partialNotFound} description={t.partialHint} />;
    }
  }
  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next && !saving) close();
      }}
    >
      <SheetContent
        finalFocus={() => finalFocus(shown)}
        className="gap-0 overflow-y-auto data-[side=right]:w-full max-sm:data-[side=right]:border-l-0 data-[side=right]:sm:max-w-[480px]"
      >
        <SheetHeader className="pr-16">
          <SheetTitle className="wrap-anywhere">
            <VisibleText text={shown} />
          </SheetTitle>
        </SheetHeader>
        <div
          ref={region}
          tabIndex={-1}
          className="flex flex-col gap-6 px-[26px] pb-[26px] outline-none"
        >
          <GroupAlerts sources={sources} heir={region} className={NARROW_ALERT} />
          {body}
        </div>
      </SheetContent>
    </Sheet>
  );
}
