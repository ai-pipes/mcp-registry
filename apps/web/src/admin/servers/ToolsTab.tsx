import type { AdminTool, ServerView } from '@mcp/contracts';
import { EyeOffIcon, TriangleAlertIcon } from 'lucide-react';
import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type Dispatch,
  type ReactNode,
  type RefObject,
  type SetStateAction,
} from 'react';
import { isAnswerLost } from '@/api/errors.ts';
import { Bar } from '@/components/Bar.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Skeleton } from '@/components/ui/skeleton';
import { Table, TableBody, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { paginate, useListState } from '@/lib/listState.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { serverPath, serverState } from './serverList.ts';
import { ToolAccessDialog } from './ToolAccessDialog.tsx';
import { filterTools, hasOwnAccess, TOOL_LIST_FILTERS } from './toolList.ts';
import { ToolRow } from './ToolRow.tsx';
import { isPersonal } from './updateFailure.ts';
import { PartlyChanged, type ToolChange, type useChangeTools } from './useChangeTools.ts';

const t = strings.tools;

type Heir = RefObject<HTMLElement | null>;

const namesOf = (list: AdminTool[]) => list.map((tool) => tool.name);
const toOptions = (labels: Record<string, string>) =>
  Object.entries(labels).map(([value, label]) => ({ value, label }));

/** Why there are no tools, as far as the latest answers tell it. */
function NoTools({ server }: { server: ServerView | undefined }) {
  const { earlierEmpty, earlierHint } = strings.users;
  if (!server) return <EmptyState title={earlierEmpty} description={earlierHint} />;
  const { none } = t;
  // Another way of signing in may have been chosen since.
  if (serverState(server) === 'needsSignIn' && isPersonal(server.auth.kind))
    return <EmptyState title={none.yet} description={none.signIn} />;
  if (server.lastSyncAt && !server.lastSyncError) {
    return <EmptyState title={none.title} description={none.lastBroughtNone} />;
  }
  // Only a successful update tells the version.
  if (server.protocolVersion !== undefined) {
    return <EmptyState title={none.title} description={none.successBroughtNone} />;
  }
  return <EmptyState title={none.yet} description={none.update} />;
}

/** What to know about the tools before the list of them. */
function ToolBars({
  server,
  tools,
  known,
  findingsShown,
  heir,
}: {
  server: ServerView;
  tools: AdminTool[];
  known: boolean;
  findingsShown: boolean;
  heir: Heir;
}) {
  const active = server.status === 'active';
  const flagged = tools.filter((tool) => tool.checks).length;
  const action = buttonVariants({ variant: 'outline', size: 'sm' });
  return (
    <>
      {active && known && tools.every((tool) => tool.hidden) && (
        <Bar tone="info" icon={EyeOffIcon} title={t.allHidden}>
          {t.allHiddenHint}
        </Bar>
      )}
      {flagged > 0 && !findingsShown && (
        <Bar
          title={t.flagged(flagged)}
          actions={
            // Without the other filters, which may leave such a tool out.
            <HandOverLink heir={heir} to="?checks=found" className={action}>
              {t.showFlagged(flagged)}
            </HandOverLink>
          }
        >
          {active && `${t.flaggedSeen} `}
          {t.flaggedHint}
        </Bar>
      )}
      {server.newTools !== 'hide' && tools.some(hasOwnAccess) && (
        <Bar
          tone="info"
          icon={TriangleAlertIcon}
          title={t.ownAccess}
          actions={
            <HandOverLink
              heir={heir}
              to={serverPath(server.slug, 'settings')}
              // Longer than a narrow phone is wide.
              className={cn(action, 'h-auto min-h-(--control-height) max-w-full whitespace-normal')}
            >
              {t.hideNew}
            </HandOverLink>
          }
        >
          {t.ownAccessHint}
        </Bar>
      )}
    </>
  );
}

/** What is selected and what can be done with it; on a phone it stays in sight while something is. */
function SelectionBar({
  selected,
  found,
  page,
  saving,
  onPage,
  onAll,
  onAccess,
  onHide,
  heir,
}: {
  selected: number;
  found: number;
  /** How many tools the page shows, and how many of them are selected. */
  page: { shown: number; selected: number };
  saving: boolean;
  onPage: (on: boolean) => void;
  onAll: () => void;
  onAccess: () => void;
  onHide: (hidden: boolean) => void;
  heir: Heir;
}) {
  const id = useId();
  const actions = useRef<HTMLDivElement>(null);
  const any = selected > 0;
  const wholePage = page.shown > 0 && page.selected === page.shown;
  const label = found > page.shown ? t.selectPage : t.selectAll;
  useLayoutEffect(() => {
    // A change may take its tools out of the list: the buttons go off, and on a phone they go.
    if (!any && actions.current?.contains(document.activeElement)) heir.current?.focus();
  }, [any, heir]);
  const button = { variant: 'outline', size: 'sm', focusableWhenDisabled: true } as const;
  const off = !any || saving;
  return (
    <div
      className={cn(
        'flex min-h-9 flex-wrap items-center gap-2.5',
        any &&
          'max-md:sticky max-md:top-21 max-md:z-2 max-md:rounded-lg max-md:border max-md:bg-card max-md:px-3 max-md:py-2.5',
      )}
    >
      <label htmlFor={id} className="flex cursor-pointer items-center gap-2.5">
        <Checkbox
          id={id}
          aria-label={label}
          checked={wholePage}
          indeterminate={page.selected > 0 && !wholePage}
          disabled={page.shown === 0}
          onCheckedChange={onPage}
        />
        {!any && <span>{label}</span>}
        {/* Always there, or a screen reader does not tell of the first one. */}
        <span role="status" className="font-semibold">
          {any && t.selected(selected)}
        </span>
      </label>
      {wholePage && selected < found && (
        <HandOverButton heir={heir} variant="link" className="px-0" onClick={onAll}>
          {t.selectFound(found)}
        </HandOverButton>
      )}
      <div
        ref={actions}
        className={cn('flex flex-wrap gap-2.5 md:ml-auto', !any && 'max-md:hidden')}
      >
        <Button {...button} disabled={off} onClick={onAccess}>
          {t.editAccess}
        </Button>
        <Button {...button} disabled={off} onClick={() => onHide(true)}>
          {t.hide}
        </Button>
        <Button {...button} disabled={off} onClick={() => onHide(false)}>
          {t.show}
        </Button>
      </div>
    </div>
  );
}

function ChangeFailed({ error }: { error: Error }) {
  return error instanceof PartlyChanged ? (
    <ErrorAlert
      title={(error.unsure ? t.partlyChangedAtLeast : t.partlyChanged)(
        error.total - error.rest.length,
        error.total,
      )}
      error={error.cause}
    />
  ) : (
    <ErrorAlert title={isAnswerLost(error) ? t.maybeChanged : t.changeFailed} error={error} />
  );
}

/** One opening of the window. */
interface Editing {
  n: number;
  tools: AdminTool[];
  open: boolean;
}

/** The names of the selected tools. The page holds them: they outlive a look at another tab. */
interface Selection {
  picked: ReadonlySet<string>;
  setPicked: Dispatch<SetStateAction<ReadonlySet<string>>>;
}

/** Only tools the list has can be selected, so nothing unseen changes. */
function ToolList({
  server,
  tools,
  known,
  change,
  picked,
  setPicked,
  heir,
}: Selection & {
  server: ServerView;
  tools: AdminTool[];
  change: ReturnType<typeof useChangeTools>;
  /** They are not out of date. */
  known: boolean;
  heir: Heir;
}) {
  const list = useListState(TOOL_LIST_FILTERS);
  const found = filterTools(tools, list.q, list.filters);
  const { rows, ...paged } = paginate(found, list.page);
  const selected = found.filter((tool) => picked.has(tool.name));
  useLayoutEffect(() => {
    // What the search and the filters leave out is not selected any more, also when it comes back.
    if (selected.length < picked.size) setPicked(new Set(namesOf(selected)));
  });
  const { error, told } = change;
  useLayoutEffect(() => {
    // Once, be it at the return from another tab.
    if (!(error instanceof PartlyChanged) || told.current === error) return;
    told.current = error;
    setPicked(new Set(error.rest));
  }, [error, told, setPicked]);
  const [editing, setEditing] = useState<Editing | null>(null);
  const results = useRef<HTMLDivElement>(null);

  const pick = (names: string[], on: boolean) =>
    setPicked((before) => {
      const next = new Set(before);
      for (const name of names) {
        if (on) next.add(name);
        else next.delete(name);
      }
      return next;
    });
  /** Ends well when only some of the tools are changed: the page tells it, the others stay selected. */
  const run = async (what: ToolChange) => {
    try {
      await change.mutateAsync(what);
    } catch (e) {
      if (!(e instanceof PartlyChanged)) throw e;
    }
  };
  const hide = (names: string[], hidden: boolean) =>
    // The page shows the failure.
    void run({ names, route: 'hidden', body: { hidden } }).catch(() => undefined);

  const option = (name: keyof typeof TOOL_LIST_FILTERS) => ({
    name,
    label: t.filters[name].label,
    any: t.filters[name].any,
    value: list.filters[name],
    options: toOptions(t.filters[name].options),
    onChange: (v: string) => list.setFilter(name, v),
  });
  const nothing = known ? undefined : strings.users.earlierNothingFound;

  let body: ReactNode;
  if (rows.length > 0) {
    body = (
      <div className="@container overflow-hidden rounded-xl border bg-card">
        <Table className="@max-[860px]:table-stacked">
          <TableHeader>
            <TableRow>
              <TableHead>
                <span className="sr-only">{t.columns.select}</span>
              </TableHead>
              <TableHead>{t.columns.name}</TableHead>
              <TableHead>{t.columns.effect}</TableHead>
              <TableHead>{t.columns.access}</TableHead>
              <TableHead>{t.columns.seen}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((tool) => (
              <ToolRow
                key={tool.name}
                tool={tool}
                selected={picked.has(tool.name)}
                onSelect={(on) => pick([tool.name], on)}
                saving={change.isPending}
                onSeen={(seen) => hide([tool.name], !seen)}
                heir={results}
              />
            ))}
          </TableBody>
        </Table>
      </div>
    );
  } else {
    const { nothingFound, nothingFoundHint, clearFilters } = strings.servers.list;
    body = (
      <EmptyState
        title={nothing ?? nothingFound}
        description={known ? nothingFoundHint : strings.users.earlierHint}
        action={
          <HandOverButton
            heir={results}
            size="default"
            variant="outline"
            onClick={() => list.clear()}
          >
            {clearFilters}
          </HandOverButton>
        }
      />
    );
  }

  return (
    <>
      <ToolBars
        server={server}
        tools={tools}
        known={known}
        findingsShown={list.filters.checks === 'found'}
        heir={heir}
      />
      {change.error && !editing?.open && <ChangeFailed error={change.error} />}
      <div className="flex flex-col gap-3">
        <ListFilters
          search={{ label: t.search, value: list.q, onChange: list.setQ }}
          filters={[option('effect'), option('seen'), option('rule'), option('checks')]}
          active={list.active}
          onClear={() => list.clear()}
        />
        <SelectionBar
          selected={selected.length}
          found={found.length}
          page={{
            shown: rows.length,
            selected: rows.filter((tool) => picked.has(tool.name)).length,
          }}
          saving={change.isPending}
          // Everything found was selected with one press, and one press takes it back.
          onPage={(on) => pick(namesOf(!on && selected.length === found.length ? found : rows), on)}
          onAll={() => pick(namesOf(found), true)}
          onAccess={() => {
            change.reset();
            setEditing({ n: (editing?.n ?? 0) + 1, tools: selected, open: true });
          }}
          onHide={(hidden) => hide(namesOf(selected), hidden)}
          heir={results}
        />
        <div
          ref={results}
          role="region"
          aria-label={strings.list.results}
          tabIndex={-1}
          // Not a control: it only holds the place, and the next Tab goes to the first tool.
          className="flex flex-col gap-3 outline-none"
        >
          {body}
          <ListPager {...paged} noun={t.noun} nothing={nothing} onPage={list.setPage} />
        </div>
      </div>
      <p className="text-[0.8125rem] text-muted-foreground">{t.effectNote}</p>
      {editing && (
        <ToolAccessDialog
          key={editing.n}
          tools={editing.tools}
          serverAccess={server.access}
          open={editing.open}
          heir={results}
          onSave={(access) =>
            run({ names: namesOf(editing.tools), route: 'access', body: { access } })
          }
          onClose={() => setEditing({ ...editing, open: false })}
        />
      )}
    </>
  );
}

/** The tools of a server as an administrator sees them, the hidden ones included. */
export function ToolsTab({
  server,
  known,
  tools,
  change,
  heir,
  ...selection
}: Selection & {
  server: ServerView;
  /** The server, when it is not out of date. */
  known: ServerView | undefined;
  tools: Loaded<AdminTool[]>;
  change: ReturnType<typeof useChangeTools>;
  /** Takes the focus of what goes from the tab. */
  heir: Heir;
}) {
  const { data, failure, retry } = tools;
  if (data === undefined) {
    return failure ? (
      <ListAlert title={t.failed} error={failure} {...retry} results={heir} />
    ) : (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  }
  if (data.length === 0) return <NoTools server={tools.known && known} />;
  return (
    <ToolList
      server={server}
      tools={data}
      known={tools.known !== undefined}
      change={change}
      heir={heir}
      {...selection}
    />
  );
}
