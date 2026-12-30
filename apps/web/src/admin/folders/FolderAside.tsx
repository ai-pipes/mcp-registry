import type { ArtifactKind, FolderView } from '@mcp/contracts';
import { Fragment, useRef, type ReactNode, type RefObject } from 'react';
import { Link } from 'react-router';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { Facts, type Fact } from '@/components/Facts.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { NARROW_PANEL_ALERT, Panel, PanelLoading } from '@/components/Panel.tsx';
import { folderUrl } from '@/folders/folderList.ts';
import { formatCount } from '@/lib/count.ts';
import { together } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { isEmpty } from './folderContents.ts';
import type { FolderUse } from './useFolderUse.ts';

const { contents: c, use: u } = strings.folders;

const LINK = 'font-medium text-brand-text underline-offset-4 hover:underline';
const BODY = 'px-4 pb-5 text-sm md:px-6';
/** Facts right under the title stand as near to it as in a card without a head of its own. */
const UNDER_TITLE = '-mt-3';
const NOTE = 'block text-[0.8125rem] text-muted-foreground';

/** The active ones and the archived ones of a kind, each number a link to its list. */
function Counted({
  folder: { slug, counts, status },
  kind,
  aria,
}: {
  folder: FolderView;
  kind: ArtifactKind;
  aria: (n: number) => string;
}) {
  const { active, archived } = counts[kind];
  // In an archived folder everything is archived.
  if (status === 'archived' && archived === 0) return u.none;
  return (
    <span className="flex flex-wrap gap-x-2.5">
      {status === 'active' && (
        <Link
          to={folderUrl({ slug, kind, status: 'active' })}
          aria-label={aria(active)}
          className={LINK}
        >
          {formatCount(active)}
        </Link>
      )}
      {archived > 0 && (
        <Link to={folderUrl({ slug, kind, status: 'archived' })} className={LINK}>
          {c.archived(archived)}
        </Link>
      )}
    </span>
  );
}

/** A number that leads to its list; that there is none only when that is known. */
function Used({
  n,
  known,
  to,
  text,
  none = u.none,
  noneBefore = u.noneBefore,
}: {
  n: number | undefined;
  known: boolean;
  to: string;
  text: (n: number) => string;
  none?: string;
  noneBefore?: string;
}): ReactNode {
  if (n === undefined) return u.unknown;
  if (n === 0) return known ? none : noneBefore;
  return (
    <Link to={to} className={LINK}>
      {text(n)}
    </Link>
  );
}

/** What is in a folder, and how it is used. */
export function FolderAside({
  folder,
  known,
  use: { given, reaching, waiting },
  heir,
}: {
  folder: FolderView;
  /** The folder is not out of date. */
  known: boolean;
  use: FolderUse;
  /** Takes the focus when a panel goes. */
  heir: RefObject<HTMLElement | null>;
}) {
  const contents = useRef<HTMLElement>(null);
  const panel = useRef<HTMLElement>(null);
  const { failure, loading, retry } = together([given, waiting]);
  const lacking = given.data === undefined || waiting.data === undefined;
  const unreached =
    given.known === undefined || reaching === undefined ? 0 : given.known - reaching;
  const facts: Fact[] = [
    [
      u.given,
      <Fragment key="given">
        <Used
          n={given.data}
          known={given.known !== undefined}
          to={`/admin/baselines?${new URLSearchParams({ folder: folder.slug })}`}
          text={u.skills}
        />
        {unreached > 0 && <span className={NOTE}>{u.unreached(unreached)}</span>}
      </Fragment>,
    ],
    [
      u.waiting,
      <Fragment key="waiting">
        <Used
          n={waiting.data}
          known={waiting.known !== undefined}
          to="/reviews"
          text={u.versions}
          none={u.noneWaits}
          noneBefore={u.noneWaitsBefore}
        />
        {waiting.data !== undefined && waiting.data > 0 && (
          <span className={NOTE}>{u.waitingArchived}</span>
        )}
      </Fragment>,
    ],
  ];
  return (
    <aside className="flex min-w-0 flex-col gap-4">
      <Panel title={c.title} ref={contents} heir={heir}>
        <div className={cn(BODY, UNDER_TITLE)}>
          {isEmpty(folder.counts) ? (
            <p className="text-muted-foreground">{known ? c.nothing : c.nothingBefore}</p>
          ) : (
            <Facts
              facts={[
                [c.skills, <Counted key="s" folder={folder} kind="skill" aria={c.skillsAria} />],
                [
                  c.subagents,
                  <Counted key="a" folder={folder} kind="subagent" aria={c.subagentsAria} />,
                ],
              ]}
            />
          )}
        </div>
      </Panel>
      <Panel title={u.title} ref={panel} heir={heir}>
        {failure && (
          <ListAlert
            className={NARROW_PANEL_ALERT}
            title={lacking ? u.failed : u.stale}
            message={artifactErrorText(failure)}
            {...retry}
            results={panel}
          />
        )}
        {loading ? (
          <PanelLoading />
        ) : (
          <div className={cn(BODY, !failure && UNDER_TITLE)}>
            <Facts facts={facts} />
          </div>
        )}
      </Panel>
    </aside>
  );
}
