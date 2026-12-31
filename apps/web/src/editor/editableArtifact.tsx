import type {
  ArtifactKind,
  ArtifactView,
  FileDiff,
  FolderView,
  ManifestFile,
} from '@mcp/contracts';
import { Fragment, useEffect, useRef, useState, type ReactNode } from 'react';
import { Link, useSearchParams } from 'react-router';
import { useArtifact, useDiff, useFolders, useVersion } from '@/api/artifacts.ts';
import { isMissing } from '@/artifacts/ArtifactFrame.tsx';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { artifactUrl, ENTRY_FILE, kindText } from '@/artifacts/kinds.ts';
import { publishable, useFolderRights } from '@/artifacts/rights.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { draftKey, loadDraft, textFile, type Draft, type DraftFile } from './draft.ts';
import { EditorPageFrame, type Heir } from './EditorFrame.tsx';
import { filesOfVersion, startFrom, type StartFrom } from './startingText.ts';
import type { EditorDraft } from './useEditorDraft.ts';

const t = strings.editor;

function Loading() {
  return (
    <div role="status">
      <span className="sr-only">{strings.common.loading}</span>
      <Skeleton className="h-64 w-full rounded-xl" />
    </div>
  );
}

/** In place of an editor while a request it needs has no answer: that it failed, or that it is coming. */
function NotYet({
  request: { failure, retry },
  title,
  heir,
}: {
  request: Pick<Loaded<unknown>, 'failure' | 'retry'>;
  title: string;
  heir: Heir;
}) {
  if (!failure) return <Loading />;
  return <ListAlert title={title} message={artifactErrorText(failure)} {...retry} results={heir} />;
}

/**
 * The artifact an edit page works on, and what stands in for the editor until it can open, or once
 * it may no longer be open: not found (hidden and missing alike), a failed read, loading, archived
 * (the artifact or its folder; told before "cannot publish"), no publish right.
 *
 * An editor that `blocked` replaces stores its draft as it goes. So the component that reads the
 * draft is mounted only while nothing is blocked: opened again, it starts from what was typed.
 */
export function useEditableArtifact(kind: ArtifactKind, slug: string) {
  const page = useRef<HTMLDivElement>(null);
  const query = useArtifact(kind, slug);
  const artifact = useLoaded(query, `${kind}/${slug}`);
  const folders = useLoaded(useFolders('all'));
  const view = artifact.data;
  const rights = useFolderRights(view?.folder.slug);
  const archived =
    view?.status === 'archived' || (rights.folder !== undefined && !rights.folderActive);
  const missing = view === undefined && isMissing(artifact.failure);
  const open = (
    <Link to={artifactUrl(kind, slug)} className={buttonVariants({ variant: 'outline' })}>
      {kindText(kind).openOne}
    </Link>
  );

  let blocked: ReactNode = null;
  if (missing) {
    blocked = (
      <EmptyState
        title={kindText(kind).notFound}
        description={strings.artifacts.page.notFoundHint}
        action={
          <Link to={artifactUrl(kind)} className={buttonVariants({ variant: 'outline' })}>
            {kindText(kind).browse}
          </Link>
        }
      />
    );
  } else if (view === undefined && artifact.failure) {
    blocked = <NotYet request={artifact} title={kindText(kind).failed} heir={page} />;
  } else if (folders.data === undefined && folders.failure) {
    blocked = <NotYet request={folders} title={strings.artifacts.page.rights.failed} heir={page} />;
  } else if (view === undefined || folders.data === undefined) {
    blocked = <Loading />;
  } else if (archived) {
    blocked = <EmptyState title={t.archived[kind]} description={t.archivedHint} action={open} />;
  } else if (!rights.canPublish) {
    blocked = (
      <EmptyState
        title={t.cannotPublish}
        description={t.cannotPublishHint(visibleText(view.folder.name))}
        action={open}
      />
    );
  }

  async function reload(): Promise<ArtifactView> {
    const result = await query.refetch();
    // A failed refetch still carries the cached version, which is not the latest.
    if (result.isError || result.data === undefined) throw result.error;
    return result.data;
  }

  return {
    view,
    /** Cached data may be stale (e.g. from the artifact page): wait for the refetch before starting. */
    fetching: query.isFetching,
    blocked,
    missing,
    reload,
    page,
  };
}

/** What `useEditableArtifact` gives to the component that opens the editor. */
export interface OpenArtifactProps {
  slug: string;
  user: string;
  view: ArtifactView;
  fetching: boolean;
  reload: () => Promise<ArtifactView>;
}

/** The stored draft of an edit page; one without a base version belongs to the "new" page. */
export function loadEditDraft(kind: ArtifactKind, slug: string, user: string) {
  const draft = loadDraft(draftKey(kind, slug), user);
  return draft?.baseVersion === undefined ? null : { ...draft, baseVersion: draft.baseVersion };
}

/**
 * Gives the edit up and starts another one; with unsaved changes it asks first. `to` is what the new
 * one begins with: the waiting version, the published one (null) or, left out, what the address names.
 */
export type StartOver = (
  drafts: Pick<EditorDraft, 'dirty' | 'drop'>,
  to?: 'waiting' | null,
) => void;

/** `StartOver` with its question. The question stays while the editor that asked goes. */
function useStartOver(
  heir: Heir,
  /** What an edit from there begins with. */
  textOf: (to: 'waiting' | null | undefined) => StartFrom | 'template',
  start: (to: 'waiting' | null | undefined) => void,
): { startOver: StartOver; question: ReactNode } {
  const [asked, setAsked] = useState<{ to: 'waiting' | null | undefined; drop: () => void }>();
  const [open, setOpen] = useState(false);
  const finalFocus = useReturnFocus(open, heir);
  return {
    startOver: ({ dirty, drop }, to) => {
      if (dirty) {
        setAsked({ to, drop });
        setOpen(true);
        return;
      }
      drop();
      start(to);
    },
    question: (
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        finalFocus={finalFocus}
        title={t.drop.title}
        description={asked && t.drop.again[textOf(asked.to)]}
        confirmLabel={t.drop.them}
        destructive
        onConfirm={() => {
          asked?.drop();
          start(asked?.to);
        }}
      />
    ),
  };
}

/** What an editor is opened with. */
interface EditorStart {
  initial: Draft;
  /** Manifest of `initial.baseVersion` (what is kept, and what of it is binary); empty when there is none. */
  baseFiles: ManifestFile[];
  /** `initial` is a stored draft. */
  restored: boolean;
  startOver: StartOver;
  /** Takes the focus of what goes from the editor. */
  heir: Heir;
}

/** `EditorStart` of an artifact that is there. */
export interface EditStart extends EditorStart {
  view: ArtifactView;
  /** Reads the artifact again (after a version conflict). */
  reload: () => Promise<ArtifactView>;
}

/** The text of a new artifact with this name. */
type Template = (slug: string) => string;

/** A new edit of `view`; undefined while the text it begins with is not there. */
function begin(
  view: ArtifactView,
  source: StartFrom | 'template',
  { user, template }: { user: string; template: Template },
  diff: FileDiff[] | undefined,
): Pick<EditorStart, 'initial' | 'baseFiles'> | undefined {
  const { kind, slug, current, entry, pending } = view;
  const initial = { user, slug, message: '', baseVersion: view.version ?? 0, reupload: [] };
  const baseFiles = current?.files ?? [];
  // The entry file of the current version comes with the artifact.
  const withText = (f: DraftFile): DraftFile =>
    f.kind === 'kept' && f.path === entry?.path ? { ...f, text: entry.content } : f;
  if (source === 'waiting' && pending) {
    if (!diff) return undefined;
    const { files, reupload } = filesOfVersion(diff, pending, current);
    const from = {
      kind: 'waiting' as const,
      versionId: pending.id,
      baseVersion: pending.baseVersion,
    };
    return { initial: { ...initial, files: files.map(withText), reupload, from }, baseFiles };
  }
  if (source === 'template') {
    return {
      initial: { ...initial, files: [textFile(ENTRY_FILE[kind], template(slug))] },
      baseFiles,
    };
  }
  const files = baseFiles.map((f) => withText({ path: f.path, kind: 'kept', size: f.size }));
  return { initial: { ...initial, files }, baseFiles };
}

interface EditArtifactProps {
  kind: ArtifactKind;
  slug: string;
  user: string;
  template: Template;
  children: (start: EditStart) => ReactNode;
}

/**
 * Starts the editor from the stored draft (on its own base version), else from the text that the
 * address names (`startFrom`). What it reads for that no longer matters once the editor is open.
 */
function OpenArtifact({
  kind,
  slug,
  user,
  template,
  view,
  fetching,
  reload,
  heir,
  children,
}: EditArtifactProps & OpenArtifactProps & { heir: Heir }) {
  const [params, setParams] = useSearchParams();
  // Not read from the address at each render: that changes a moment after the edit is given up.
  const [asked, setAsked] = useState(() => params.get('from'));
  const [draft, setDraft] = useState(() => loadEditDraft(kind, slug, user));
  const [start, setStart] = useState<Pick<EditorStart, 'initial' | 'baseFiles'> | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  const source = startFrom(view, asked);
  const wait = fetching || refreshing;
  // A draft from an older version: that version's manifest tells which kept files are binary.
  const draftBase = draft?.baseVersion ?? 0;
  const otherBase = draftBase > 0 && draftBase !== view.version;
  const base = useLoaded(
    useVersion(kind, slug, draftBase, { enabled: start === null && otherBase }),
    String(draftBase),
  );
  const reads = start === null && draft === null && source === 'waiting';
  // Surely of the version that waits; when another one takes its place, that one is read.
  const diff = useLoaded(
    useDiff(kind, slug, 0, 'pending', {
      enabled: reads && !wait,
      pendingId: view.pending?.id,
      confirm: true,
    }),
    view.pending?.id,
  );

  useEffect(() => {
    if (start) return;
    if (draft) {
      const manifest = otherBase ? base.data?.files : view.current?.files;
      const baseFiles = draftBase > 0 ? manifest : [];
      if (baseFiles) setStart({ initial: draft, baseFiles });
      return;
    }
    // From an old version the first save would hit a conflict that is none.
    if (wait) return;
    const next = begin(view, source, { user, template }, diff.data);
    if (next) setStart(next);
  }, [
    start,
    draft,
    draftBase,
    otherBase,
    base.data,
    wait,
    view,
    source,
    user,
    template,
    diff.data,
  ]);

  const { startOver, question } = useStartOver(
    heir,
    (to) => startFrom(view, to === undefined ? asked : to),
    (to) => {
      if (to !== undefined) {
        setAsked(to);
        setParams(
          (last) => {
            const next = new URLSearchParams(last);
            if (to === null) next.delete('from');
            else next.set('from', to);
            return next;
          },
          { replace: true },
        );
      }
      setDraft(null);
      setStart(null);
      setRefreshing(true);
      // Failed, the edit begins from what is known.
      void reload()
        .catch(() => undefined)
        .finally(() => setRefreshing(false));
    },
  );

  let body: ReactNode;
  if (start) {
    body = children({ ...start, restored: draft !== null, view, reload, startOver, heir });
  } else if (draft) {
    body = <NotYet request={base} title={t.baseFailed} heir={heir} />;
  } else if (reads) {
    body = <NotYet request={diff} title={t.waitingFailed} heir={heir} />;
  } else {
    body = <Loading />;
  }
  return (
    <>
      {body}
      {question}
    </>
  );
}

/** An edit page: the editor (`children`), or what stands in for it. */
export function EditArtifact(props: EditArtifactProps) {
  const { kind, slug } = props;
  const { view, blocked, missing, page, ...rest } = useEditableArtifact(kind, slug);
  return (
    <EditorPageFrame kind={kind} slug={missing ? undefined : slug} page={page}>
      {blocked ?? (view && <OpenArtifact {...props} {...rest} view={view} heir={page} />)}
    </EditorPageFrame>
  );
}

interface NewArtifactProps {
  kind: ArtifactKind;
  user: string;
  template: Template;
  children: (start: NewStart) => ReactNode;
}

/** `EditorStart` of a new artifact. */
export interface NewStart extends EditorStart {
  /** The folders the caller can publish into. */
  folders: FolderView[];
}

/**
 * A "new" page: the editor (`children`), starting from the stored draft, else from the template. The
 * folder is for the person to choose, unless there is only one they may publish into. While folders
 * load, were refused, or none can be published into, that is shown.
 */
export function NewArtifact(props: NewArtifactProps) {
  const { kind } = props;
  const page = useRef<HTMLDivElement>(null);
  const folders = useLoaded(useFolders('all'));
  const offered = publishable(folders.data ?? []);
  let body: ReactNode;
  if (folders.data === undefined) {
    body = <NotYet request={folders} title={strings.folders.list.failed} heir={page} />;
  } else if (offered.length === 0) {
    body = (
      <EmptyState
        title={t.noFolders}
        description={t.noFoldersHint}
        action={
          <Link to={artifactUrl(kind)} className={buttonVariants({ variant: 'outline' })}>
            {kindText(kind).browse}
          </Link>
        }
      />
    );
  } else {
    body = <OpenNewArtifact {...props} folders={offered} heir={page} />;
  }
  return (
    <EditorPageFrame kind={kind} slug={undefined} page={page}>
      {body}
    </EditorPageFrame>
  );
}

/** Mounted with the editor, so the draft is read each time the editor opens. */
function OpenNewArtifact({
  kind,
  user,
  template,
  children,
  folders,
  heir,
}: NewArtifactProps & { folders: FolderView[]; heir: Heir }) {
  const open = () => {
    const only = folders.length === 1 ? folders[0]?.slug : undefined;
    const draft = loadDraft(draftKey(kind), user);
    const own = draft?.baseVersion === undefined ? draft : null;
    const files = [textFile(ENTRY_FILE[kind], template(''))];
    const { folder, ...rest } = own ?? { user, slug: '', message: '', files, reupload: [] };
    // Into the folder of a draft the caller may publish no longer.
    const chosen = folders.some((f) => f.slug === folder) ? folder : only;
    return {
      initial: { ...rest, ...(chosen !== undefined && { folder: chosen }) },
      restored: own !== null,
    };
  };
  const [start, setStart] = useState(() => ({ ...open(), edit: 0 }));
  const { startOver, question } = useStartOver(
    heir,
    () => 'template',
    () => setStart(({ edit }) => ({ ...open(), edit: edit + 1 })),
  );
  const { edit, ...opened } = start;
  return (
    <>
      <Fragment key={edit}>
        {children({ ...opened, baseFiles: [], folders, startOver, heir })}
      </Fragment>
      {question}
    </>
  );
}
