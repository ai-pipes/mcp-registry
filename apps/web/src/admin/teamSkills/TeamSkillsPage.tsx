import type { ArtifactSummary, Baseline } from '@mcp/contracts';
import { LockIcon, PlusIcon } from 'lucide-react';
import { useEffect, useRef, useState, type RefObject } from 'react';
import { Link } from 'react-router';
import { audienceOptions } from '@/admin/servers/serverList.ts';
import { useRemoveBaseline } from '@/api/artifactMutations.ts';
import { useAllActiveArtifacts, useBaselines, useFolders } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Held } from '@/components/ItemRow.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD } from '@/components/Panel.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { paginate, useListState } from '@/lib/listState.ts';
import { LOCALE } from '@/lib/locale.ts';
import { notify } from '@/lib/notify.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { GiveOutSheet } from './GiveOutSheet.tsx';
import { filterGiven, givenTo, reachOf, type Reach } from './teamSkills.ts';

const t = strings.teamSkills;

const REMOVE = ['may', 'cannot'] as const;

type Heir = RefObject<HTMLElement | null>;

function WhoGetsIt({ given, reach }: { given: Baseline; reach: Reach }) {
  const nobody = reach === 'archived' || reach === 'unpublished' ? t.nobody[reach] : undefined;
  if (nobody === undefined) {
    return <VisibleText text={given.access.kind === 'all' ? t.everyoneAlone : givenTo(given)} />;
  }
  return (
    <>
      <StatusLabel tone="warning">{nobody.state}</StatusLabel>
      <div className="text-[0.8125rem] text-muted-foreground">
        <VisibleText text={nobody.why(givenTo(given))} />
      </div>
    </>
  );
}

function GivenRow({
  given,
  reach,
  folder,
  heir,
  onChange,
  onStop,
}: {
  given: Baseline;
  reach: Reach;
  folder: string;
  heir: Heir;
  onChange: () => void;
  onStop: () => void;
}) {
  const { skill, mode } = given;
  return (
    <TableRow>
      <TableCell className="whitespace-normal wrap-anywhere @min-[860px]:min-w-44">
        <Link
          to={artifactUrl('skill', skill)}
          className="font-semibold underline-offset-4 hover:underline"
        >
          <VisibleText text={skill} />
        </Link>
      </TableCell>
      <TableCell
        data-label={t.columns.folder}
        className="whitespace-normal wrap-anywhere @min-[860px]:min-w-38"
      >
        <VisibleText text={folder} />
      </TableCell>
      <TableCell data-label={t.whoShort} className="whitespace-normal wrap-anywhere">
        <WhoGetsIt given={given} reach={reach} />
      </TableCell>
      {/* An icon would set the line of its text apart from the rows without one. */}
      <TableCell data-label={t.columns.people} className="*:align-middle">
        {mode === 'required' ? (
          <Held icon={LockIcon}>{t.removal.cannot}</Held>
        ) : (
          <span className="inline-flex text-[0.8125rem] font-[550] text-muted-foreground">
            {t.removal.may}
          </span>
        )}
      </TableCell>
      <TableCell>
        <div className="flex justify-end gap-2.5">
          <HandOverButton
            heir={heir}
            variant="outline"
            aria-label={t.changeAria(skill)}
            onClick={onChange}
          >
            {t.change}
          </HandOverButton>
          <HandOverButton
            heir={heir}
            variant="ghost"
            className="text-destructive hover:text-destructive"
            aria-label={t.stopAria(skill)}
            onClick={onStop}
          >
            {t.stop}
          </HandOverButton>
        </div>
      </TableCell>
    </TableRow>
  );
}

/** The question before a skill is given out no more. Outside the row, which leaves the list first. */
function StopDialog({
  skill,
  open,
  onOpenChange,
  heir,
}: {
  skill: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  heir: Heir;
}) {
  const { mutateAsync } = useRemoveBaseline();
  const finalFocus = useReturnFocus(open, heir);
  return (
    <ConfirmDialog
      trigger={null}
      open={open}
      onOpenChange={onOpenChange}
      title={t.stopTitle(skill)}
      description={t.stopDescription}
      confirmLabel={t.stop}
      destructive
      errorText={artifactErrorText}
      finalFocus={finalFocus}
      onConfirm={async () => {
        await mutateAsync(skill);
        notify.success(t.stopped);
      }}
    />
  );
}

/**
 * Whether a skill that is given out gets to anybody. One that is missing from active skills read
 * before the list of what is given out may be new. They are then read again, once for each answer of
 * that list, and until they come only a skill that was missing before is called archived.
 */
function useReach(given: Loaded<Baseline[]>, active: Loaded<ArtifactSummary[]>) {
  const slugs = new Set(active.known?.map(({ slug }) => slug));
  const missing = (given.data ?? []).map(({ skill }) => skill).filter((slug) => !slugs.has(slug));
  const behind =
    active.known !== undefined && active.updatedAt < given.updatedAt && missing.length > 0;
  const [confirmed, setConfirmed] = useState<string[]>([]);
  if (active.known !== undefined && !behind && confirmed.join() !== missing.join()) {
    setConfirmed(missing);
  }
  const asked = useRef(0);
  const { onRetry, retrying } = active.retry;
  useEffect(() => {
    // An answer that is on its way will do.
    if (!behind || retrying || asked.current === given.updatedAt) return;
    asked.current = given.updatedAt;
    onRetry();
  }, [behind, retrying, given.updatedAt, onRetry]);
  return (b: Baseline): Reach => {
    const reach = reachOf(b, active.known);
    return reach === 'archived' && behind && !confirmed.includes(b.skill) ? 'unknown' : reach;
  };
}

/** `/admin/baselines`: the skills that people's agents get without asking (admins only). */
export function TeamSkillsPage() {
  const results = useRef<HTMLDivElement>(null);
  const given = useLoaded(useBaselines());
  const active = useLoaded(useAllActiveArtifacts('skill'));
  const reachIn = useReach(given, active);
  // Only for the names: a folder that is not among them shows its slug.
  const folders = useLoaded(useFolders('all'));
  // `n` counts the openings: each begins anew.
  const [sheet, setSheet] = useState<{ n: number; open: boolean; skill: string | undefined }>({
    n: 0,
    open: false,
    skill: undefined,
  });
  const openSheet = (skill?: string) => setSheet(({ n }) => ({ n: n + 1, open: true, skill }));
  const [stop, setStop] = useState({ skill: '', open: false });

  // The list comes with the rest. Once an attempt has failed, it does not wait for the next.
  const waiting =
    given.loading ||
    (given.data !== undefined &&
      given.data.length > 0 &&
      [active, folders].some((part) => part.loading && !part.retrying));
  const data = waiting ? undefined : given.data;
  const all = data ?? [];
  const known = given.known !== undefined;

  const names = new Map((folders.data ?? []).map(({ slug, name }) => [slug, name]));
  const nameOf = (slug: string) => names.get(slug) ?? slug;
  const folderOptions = [...new Set(all.map(({ folder }) => folder))]
    .map((slug) => ({ value: slug, label: nameOf(slug) }))
    .toSorted((a, b) => a.label.localeCompare(b.label, LOCALE));
  const whoOptions = audienceOptions(all);
  const list = useListState({
    folder: folderOptions.map(({ value }) => value),
    who: whoOptions.map(({ value }) => value),
    remove: REMOVE,
  });
  const { folder, who } = list.filters;
  const remove = REMOVE.find((value) => value === list.filters.remove) ?? '';
  const { rows, ...paged } = paginate(
    filterGiven(all, { q: list.q, folder, who, remove }),
    list.page,
  );
  const filled = all.length > 0;
  const empty = data?.length === 0 && known;

  const giveOut = (
    <Button onClick={() => openSheet()}>
      <PlusIcon aria-hidden />
      {t.give}
    </Button>
  );
  const { nothingFound, nothingFoundHint } = strings.servers.list;
  const { earlierEmpty, earlierNothingFound, earlierHint } = strings.users;
  /** What the status under the list says in place of "0 skills". */
  const nothing = known ? undefined : earlierNothingFound;

  let body;
  if (waiting) {
    body = (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  } else if (empty) {
    body = <EmptyState title={t.empty} description={t.emptyHint} action={giveOut} />;
  } else if (rows.length > 0) {
    body = (
      <div className={`@container ${CARD}`}>
        <Table className="@max-[860px]:table-stacked">
          <TableHeader>
            <TableRow>
              <TableHead>{t.columns.skill}</TableHead>
              <TableHead>{t.columns.folder}</TableHead>
              <TableHead>{t.columns.who}</TableHead>
              <TableHead>{t.columns.people}</TableHead>
              <TableHead>
                <span className="sr-only">{t.columns.actions}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((b) => (
              <GivenRow
                key={b.skill}
                given={b}
                reach={reachIn(b)}
                folder={nameOf(b.folder)}
                heir={results}
                onChange={() => openSheet(b.skill)}
                onStop={() => setStop({ skill: b.skill, open: true })}
              />
            ))}
          </TableBody>
        </Table>
      </div>
    );
  } else if (filled) {
    body = (
      <EmptyState
        title={nothing ?? nothingFound}
        description={known ? nothingFoundHint : earlierHint}
        action={
          <Button
            variant="outline"
            onClick={() => {
              list.clear();
              // This button disappears: the focus stays with the list.
              results.current?.focus();
            }}
          >
            {strings.log.clearFilters}
          </Button>
        }
      />
    );
  } else if (data) {
    body = <EmptyState title={earlierEmpty} description={earlierHint} />;
  }

  return (
    <div className="flex w-full flex-col gap-7">
      <PageHeader
        title={t.title}
        description={t.description}
        // The empty state has the same button.
        actions={!empty && giveOut}
      />
      {given.failure && (
        <ListAlert
          title={given.data ? t.stale : t.failed}
          message={artifactErrorText(given.failure)}
          {...given.retry}
          results={results}
        />
      )}
      {filled && active.failure && (
        <ListAlert
          title={t.reachFailed}
          message={artifactErrorText(active.failure)}
          {...active.retry}
          results={results}
        />
      )}
      {filled && (
        <ListFilters
          search={{ label: t.search, value: list.q, onChange: list.setQ }}
          filters={[
            {
              name: 'folder',
              label: t.columns.folder,
              any: t.anyFolder,
              value: folder,
              options: folderOptions,
              onChange: (v) => list.setFilter('folder', v),
            },
            {
              name: 'who',
              label: t.columns.who,
              any: t.anyWho,
              value: who,
              options: whoOptions,
              onChange: (v) => list.setFilter('who', v),
            },
            {
              name: 'remove',
              label: t.sheet.remove,
              any: t.anyRemoval,
              value: remove,
              options: REMOVE.map((value) => ({ value, label: t.removal[value] })),
              onChange: (v) => list.setFilter('remove', v),
            },
          ]}
          active={list.active}
          onClear={list.clear}
        />
      )}
      <div
        ref={results}
        role="region"
        aria-label={strings.list.results}
        tabIndex={-1}
        // Not a control: it only holds the place, and the next Tab goes to the list.
        className="flex flex-col gap-7 outline-none"
      >
        {body}
        {filled && <ListPager {...paged} noun={t.noun} onPage={list.setPage} nothing={nothing} />}
      </div>
      <GiveOutSheet
        key={sheet.n}
        skill={sheet.skill}
        given={given}
        open={sheet.open}
        heir={results}
        onClose={() => setSheet((s) => ({ ...s, open: false }))}
      />
      <StopDialog
        {...stop}
        onOpenChange={(open) => setStop((s) => ({ ...s, open }))}
        heir={results}
      />
    </div>
  );
}
