import type { ArtifactView, FolderView, ManifestFile } from '@mcp/contracts';
import { TriangleAlertIcon } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { useCreateArtifact, usePublishVersion } from '@/api/artifactMutations.ts';
import {
  fileUrl,
  useArtifact,
  useArtifactText,
  useDiff,
  useFolders,
  useVersion,
} from '@/api/artifacts.ts';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { artifactUrl, ENTRY_FILE, kindText } from '@/artifacts/kinds.ts';
import { useFolderRights, usePublishableFolders } from '@/artifacts/rights.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Card, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { Textarea } from '@/components/ui/textarea';
import { notify } from '@/lib/notify.ts';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import { strings } from '@/strings.ts';
import { buildUpload } from './buildUpload.ts';
import { CodeEditor } from './CodeEditor.tsx';
import { clearDraft, draftKey, loadDraft, saveDraft, type Draft, type DraftFile } from './draft.ts';
import { FilesPanel } from './FilesPanel.tsx';
import { checkLimits } from './limits.ts';
import { filesFromPendingDiff } from './pendingFiles.ts';

const KIND = 'skill';
const ENTRY = ENTRY_FILE[KIND];
const SLUG_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/;
const MAX_SLUG = 64;
const MAX_MESSAGE = 2000;
const DRAFT_DEBOUNCE_MS = 500;
const t = strings.editor;

const encoder = new TextEncoder();
const utf8Size = (text: string) => encoder.encode(text).length;

const textFile = (path: string, text: string): DraftFile => ({
  path,
  kind: 'text',
  text,
  size: utf8Size(text),
});

interface Conflict {
  /** The version the edit started from. */
  base: number;
  /** The artifact's current version now, and its manifest. */
  latest: number;
  latestFiles: ManifestFile[];
  /** Kept paths `latest` no longer has that cannot be turned into text (binary). */
  missing: string[];
}

/** The field a refusal of the save belongs to (new skill only), with its text. */
function fieldOf(error: unknown): { field: 'slug' | 'folder'; text: string } | null {
  if (!isApiError(error)) return null;
  if (error.code === 'exists') return { field: 'slug', text: t.slugTaken };
  if (error.code === 'invalid_slug') return { field: 'slug', text: artifactErrorText(error) };
  if (error.code === 'invalid_request' && error.message.startsWith('slug: ')) {
    return { field: 'slug', text: error.message };
  }
  if (error.code === 'invalid_request' && error.message.startsWith('folder: ')) {
    return { field: 'folder', text: error.message };
  }
  return null;
}

/**
 * The editor of one text file. A kept file without a cached text is read from the base version
 * first; the first edit turns it into a `text` file while the same `CodeEditor` stays mounted.
 */
function FileEditor({
  slug,
  file,
  version,
  onChange,
}: {
  slug: string | undefined;
  file: DraftFile;
  version: number | undefined;
  onChange: (text: string) => void;
}) {
  const fetchBase =
    file.text === undefined && slug !== undefined && version !== undefined && version > 0;
  const base = useArtifactText(KIND, slug ?? '', file.path, version, { enabled: fetchBase });
  const text = file.text ?? base.data;
  if (text === undefined) {
    if (base.isError) return <ErrorAlert message={artifactErrorText(base.error)} />;
    return <Skeleton className="h-80 w-full" />;
  }
  return (
    <CodeEditor
      value={text}
      onChange={onChange}
      language={file.path.endsWith('.md') ? 'markdown' : 'text'}
      label={t.editorLabel(file.path)}
    />
  );
}

interface EditorProps {
  /** Undefined on the "new skill" page. */
  slug: string | undefined;
  initial: Draft;
  /** Manifest of `initial.baseVersion` (binary flags of kept files); empty when there is none. */
  baseFiles: ManifestFile[];
  restored: boolean;
  /** Folders to choose from on the "new skill" page. */
  folders?: FolderView[];
  /** A pending version waits for review: the save replaces it. */
  replacesPending?: boolean;
  /** Reads the artifact again (after a version conflict). */
  reload?: () => Promise<ArtifactView>;
}

function SkillEditor({
  slug,
  initial,
  baseFiles: initialBaseFiles,
  restored,
  folders = [],
  replacesPending = false,
  reload,
}: EditorProps) {
  const isNew = slug === undefined;
  const key = draftKey(KIND, slug ?? 'new');
  const navigate = useNavigate();
  const create = useCreateArtifact(KIND);
  const publish = usePublishVersion(KIND, slug ?? '');

  const [slugInput, setSlugInput] = useState(initial.slug);
  const [folderInput, setFolderInput] = useState(initial.folder ?? '');
  const [message, setMessage] = useState(initial.message);
  const [files, setFiles] = useState<DraftFile[]>(initial.files);
  const [baseVersion, setBaseVersion] = useState(initial.baseVersion);
  const [baseFiles, setBaseFiles] = useState(initialBaseFiles);
  const [reupload, setReupload] = useState(initial.reupload);
  const [selected, setSelected] = useState<string>(ENTRY);
  const [dirty, setDirty] = useState(restored);
  const [draftKept, setDraftKept] = useState(true);
  const [slugError, setSlugError] = useState<string | null>(null);
  const [folderError, setFolderError] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [conflict, setConflict] = useState<Conflict | null>(null);
  const [saving, setSaving] = useState(false);

  const draft: Draft = {
    user: initial.user,
    slug: isNew ? slugInput : slug,
    ...(isNew && folderInput !== '' ? { folder: folderInput } : {}),
    ...(baseVersion === undefined ? {} : { baseVersion }),
    message,
    files,
    reupload,
  };
  // Read outside render (timers, the blocker, unmount): updated after every commit.
  const draftRef = useRef(draft);
  const dirtyRef = useRef(dirty);
  useEffect(() => {
    draftRef.current = draft;
    dirtyRef.current = dirty;
  });
  /** Set once the edit is saved or abandoned: leaving no longer needs a confirmation. */
  const doneRef = useRef(false);

  // Said once, on open (StrictMode runs effects twice; the ref survives that).
  const toldRef = useRef(false);
  useEffect(() => {
    if (!restored || toldRef.current) return;
    toldRef.current = true;
    notify.success(t.draftRestored);
  }, [restored]);

  // The draft follows every change (debounced) and is flushed on unmount, e.g. when a 401 shows
  // the sign-in page in place of the editor.
  useEffect(() => {
    if (!dirty) return undefined;
    const timer = setTimeout(
      () => setDraftKept(saveDraft(key, draftRef.current)),
      DRAFT_DEBOUNCE_MS,
    );
    return () => clearTimeout(timer);
  }, [dirty, key, slugInput, folderInput, message, files, baseVersion, reupload]);
  useEffect(
    () => () => {
      if (dirtyRef.current && !doneRef.current) saveDraft(key, draftRef.current);
    },
    [key],
  );

  const leaveDialog = useLeaveGuard({ dirty, doneRef, onLeave: () => clearDraft(key) });

  function changed() {
    setDirty(true);
    setFormError(null);
  }

  function setFileText(path: string, text: string) {
    setFiles((prev) => prev.map((f) => (f.path === path ? textFile(path, text) : f)));
    changed();
  }

  function onSlugChange(next: string) {
    setFiles((prev) =>
      prev.map((f) =>
        // An untouched template follows the slug.
        f.path === ENTRY && f.kind === 'text' && f.text === t.template(slugInput)
          ? textFile(ENTRY, t.template(next))
          : f,
      ),
    );
    setSlugInput(next);
    setSlugError(null);
    changed();
  }

  function addFile(path: string) {
    setFiles((prev) => [...prev, textFile(path, '')]);
    setReupload((prev) => prev.filter((p) => p !== path));
    setSelected(path);
    changed();
  }

  function uploadFiles(added: DraftFile[]) {
    const paths = new Set(added.map((f) => f.path));
    setFiles((prev) => [...prev.filter((f) => !paths.has(f.path)), ...added]);
    setReupload((prev) => prev.filter((p) => !paths.has(p)));
    changed();
  }

  function removeFile(path: string) {
    setFiles((prev) => prev.filter((f) => f.path !== path));
    if (selected === path) setSelected(ENTRY);
    changed();
  }

  /** Client checks, then the request; a refusal goes under its field or into the form alert. */
  async function save(setToSave: DraftFile[], base: number | undefined) {
    setFormError(null);
    if (isNew) {
      if (slugInput === '') return setSlugError(t.slugRequired);
      if (!SLUG_RE.test(slugInput) || slugInput.length > MAX_SLUG) {
        return setSlugError(t.slugInvalid);
      }
      if (folderInput === '') return setFolderError(t.folderRequired);
    }
    const limit = checkLimits(setToSave, KIND);
    if (limit !== null) return setFormError(limit);
    setSaving(true);
    setSlugError(null);
    setFolderError(null);
    // Stored before the request: a 401 shows the sign-in page, and the draft must be there after.
    setDraftKept(
      saveDraft(key, {
        ...draftRef.current,
        files: setToSave,
        ...(base === undefined ? {} : { baseVersion: base }),
      }),
    );
    try {
      const result = isNew
        ? await create.mutateAsync(
            buildUpload({ slug: slugInput, folder: folderInput, message, files: setToSave }),
          )
        : await publish.mutateAsync(
            buildUpload({
              ...(base === undefined ? {} : { baseVersion: base }),
              message,
              files: setToSave,
            }),
          );
      doneRef.current = true;
      clearDraft(key);
      setDirty(false);
      const { version } = result;
      if (version.state === 'published' && version.number !== null) {
        notify.success(isNew ? t.created : t.saved(version.number));
      } else {
        notify.success(strings.artifacts.submittedForReview);
      }
      await navigate(artifactUrl(KIND, result.slug));
    } catch (e) {
      if (isApiError(e) && e.status === 401) return; // the sign-in page shows in place
      if (
        !isNew &&
        base !== undefined &&
        reload &&
        isApiError(e) &&
        e.code === 'version_conflict'
      ) {
        try {
          const latest = await reload();
          if (latest.version === null || latest.current === null) {
            setFormError(artifactErrorText(e));
          } else {
            setConflict({
              base,
              latest: latest.version,
              latestFiles: latest.current.files,
              missing: [],
            });
          }
        } catch (loadError) {
          setFormError(artifactErrorText(loadError));
        }
        return;
      }
      const field = isNew ? fieldOf(e) : null;
      if (field?.field === 'slug') setSlugError(field.text);
      else if (field?.field === 'folder') setFolderError(field.text);
      else setFormError(artifactErrorText(e));
    } finally {
      setSaving(false);
    }
  }

  /**
   * "Save over version N": the same set on top of N. Kept paths N no longer has are sent as text
   * read from the base version; binary ones cannot be, so they are listed and nothing is sent.
   * Files N added are kept; files we removed stay removed.
   */
  async function overwrite(c: Conflict) {
    if (slug === undefined) return;
    const latestPaths = new Set(c.latestFiles.map((f) => f.path));
    const meta = new Map(baseFiles.map((f) => [f.path, f]));
    const gone = (f: DraftFile) => f.kind === 'kept' && !latestPaths.has(f.path);
    const readable = (f: DraftFile) => {
      const info = meta.get(f.path);
      return f.text !== undefined || (info !== undefined && !info.binary);
    };
    const missing = files.filter((f) => gone(f) && !readable(f)).map((f) => f.path);
    if (missing.length > 0) return setConflict({ ...c, missing });
    setSaving(true);
    let next: DraftFile[];
    try {
      const latestSize = new Map(c.latestFiles.map((f) => [f.path, f.size]));
      const ours = await Promise.all(
        files.map(async (f): Promise<DraftFile> => {
          if (gone(f)) {
            const text = f.text ?? (await api.getText(fileUrl(KIND, slug, f.path, c.base)));
            return textFile(f.path, text);
          }
          // Kept now means N's file: a cached text of the old base must not be shown or resent.
          if (f.kind === 'kept') {
            return { path: f.path, kind: 'kept', size: latestSize.get(f.path) ?? f.size };
          }
          return f;
        }),
      );
      const known = new Set([...files.map((f) => f.path), ...meta.keys()]);
      const added: DraftFile[] = c.latestFiles
        .filter((f) => !known.has(f.path))
        .map((f) => ({ path: f.path, kind: 'kept', size: f.size }));
      next = [...ours, ...added];
    } catch (e) {
      setFormError(artifactErrorText(e));
      return;
    } finally {
      setSaving(false);
    }
    setConflict(null);
    setFiles(next);
    setBaseVersion(c.latest);
    setBaseFiles(c.latestFiles);
    await save(next, c.latest);
  }

  const current = files.find((f) => f.path === selected) ?? files.find((f) => f.path === ENTRY);
  const folderItems = folders.map((f) => ({ value: f.slug, label: f.name }));

  function fileBody(f: DraftFile | undefined) {
    if (!f) return null;
    if (f.kind === 'upload') return <EmptyState title={f.path} description={t.uploadedFile} />;
    if (f.kind === 'kept' && f.text === undefined) {
      const info = baseFiles.find((b) => b.path === f.path);
      if (!info || info.binary) return <EmptyState title={f.path} description={t.notEditable} />;
    }
    return (
      <FileEditor
        key={f.path}
        slug={slug}
        file={f}
        version={baseVersion}
        onChange={(text) => setFileText(f.path, text)}
      />
    );
  }

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-semibold break-words">
          {isNew ? t.newTitle : t.editTitle(slug)}
        </h1>
      </header>

      {conflict && (
        <Card role="alert" className="border-destructive/50">
          <CardHeader className="gap-3">
            <CardTitle className="flex items-center gap-2">
              <TriangleAlertIcon aria-hidden className="size-4 text-destructive" />
              {t.conflict(conflict.latest)}
            </CardTitle>
            {conflict.missing.length > 0 && (
              <CardDescription className="text-destructive">
                {t.conflictMissing(conflict.latest, conflict.missing.join(', '))}
              </CardDescription>
            )}
            <div className="flex flex-wrap gap-2">
              {/* A new tab: the edits on this page stay as they are. */}
              <a
                className={buttonVariants({ variant: 'outline' })}
                href={`${artifactUrl(KIND, slug, 'diff')}?from=${conflict.base}&to=${conflict.latest}`}
                target="_blank"
                rel="noopener noreferrer"
              >
                {t.viewChanges}
              </a>
              <Button disabled={saving} onClick={() => void overwrite(conflict)}>
                {t.overwrite(conflict.latest)}
              </Button>
            </div>
          </CardHeader>
        </Card>
      )}

      {replacesPending && (
        <p className="rounded-md border bg-muted px-3 py-2 text-sm">{t.replacesPending}</p>
      )}
      {reupload.length > 0 && (
        <p className="rounded-md border bg-muted px-3 py-2 text-sm">
          {t.reupload(reupload.join(', '))}
        </p>
      )}
      {!draftKept && (
        <p role="status" className="text-sm text-destructive">
          {t.draftNotSaved}
        </p>
      )}

      {isNew && (
        <div className="flex max-w-md flex-col gap-2">
          <Label id="skill-folder-label">{t.folder}</Label>
          <Select
            items={folderItems}
            value={folderInput}
            onValueChange={(v) => {
              if (typeof v !== 'string') return;
              setFolderInput(v);
              setFolderError(null);
              changed();
            }}
          >
            <SelectTrigger
              aria-labelledby="skill-folder-label"
              aria-invalid={folderError !== null || undefined}
              aria-describedby={folderError ? 'skill-folder-error' : undefined}
              className="w-full"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {folderItems.map((f) => (
                <SelectItem key={f.value} value={f.value}>
                  {f.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {folderError && (
            <p id="skill-folder-error" role="alert" className="text-sm text-destructive">
              {folderError}
            </p>
          )}
          <Label htmlFor="skill-slug">{t.slug}</Label>
          <Input
            id="skill-slug"
            value={slugInput}
            maxLength={200}
            autoComplete="off"
            spellCheck={false}
            aria-invalid={slugError !== null || undefined}
            aria-describedby={slugError ? 'skill-slug-error skill-slug-hint' : 'skill-slug-hint'}
            onChange={(e) => onSlugChange(e.target.value)}
          />
          <p id="skill-slug-hint" className="text-sm text-muted-foreground">
            {t.slugHint}
          </p>
          {slugError && (
            <p id="skill-slug-error" role="alert" className="text-sm text-destructive">
              {slugError}
            </p>
          )}
        </div>
      )}

      <div className="grid gap-6 md:grid-cols-[minmax(14rem,18rem)_minmax(0,1fr)]">
        <FilesPanel
          files={files}
          entry={ENTRY}
          selected={current?.path}
          onSelect={setSelected}
          onAdd={addFile}
          onUpload={uploadFiles}
          onRemove={removeFile}
        />
        <div className="flex min-w-0 flex-col gap-2">
          <h2 className="font-mono text-sm text-muted-foreground">{current?.path}</h2>
          {fileBody(current)}
        </div>
      </div>

      <form
        className="flex flex-col gap-3"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          void save(files, baseVersion);
        }}
      >
        <div className="flex flex-col gap-2">
          <Label htmlFor="change-message">{t.message}</Label>
          <Textarea
            id="change-message"
            value={message}
            maxLength={MAX_MESSAGE}
            placeholder={t.messagePlaceholder}
            onChange={(e) => {
              setMessage(e.target.value);
              changed();
            }}
          />
        </div>
        {formError !== null && <ErrorAlert message={formError} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={saving}>
            {saving ? t.saving : t.save}
          </Button>
          <Link
            to={isNew ? artifactUrl(KIND) : artifactUrl(KIND, slug)}
            className={buttonVariants({ variant: 'outline' })}
          >
            {t.cancel}
          </Link>
        </div>
      </form>

      {leaveDialog}
    </div>
  );
}

/** The starting set of an artifact that has a published version: its manifest, all kept. */
function filesOf(view: ArtifactView & { current: NonNullable<ArtifactView['current']> }) {
  return view.current.files.map((f): DraftFile =>
    f.path === ENTRY && view.entry?.path === ENTRY
      ? { path: f.path, kind: 'kept', text: view.entry.content, size: f.size }
      : { path: f.path, kind: 'kept', size: f.size },
  );
}

/**
 * `/skills/:slug/edit`: the stored draft (from its own base version), else the current version;
 * with nothing published (Review Focus 1) `baseVersion` 0 and the files of the pending version
 * rebuilt from its diff, or the template when there is none. "Archived" is told before "cannot
 * publish".
 */
function EditSkill({ slug, user }: { slug: string; user: string }) {
  const key = draftKey(KIND, slug);
  // A draft without a base version belongs to the "new skill" page.
  const [draft] = useState(() => {
    const d = loadDraft(key, user);
    return d?.baseVersion === undefined ? null : d;
  });
  const artifact = useArtifact(KIND, slug);
  const folders = useFolders('all');
  const view = artifact.data;
  const rights = useFolderRights(view?.folder.slug);
  const archived =
    view?.status === 'archived' || (rights.folder !== undefined && !rights.folderActive);
  const editable = view !== undefined && !archived && rights.canPublish;

  const published = view?.version ?? null;
  const base = draft?.baseVersion ?? published ?? 0;
  // A draft from an older version: that version's manifest tells which kept files are binary.
  const otherBase = base > 0 && base !== published;
  const baseQuery = useVersion(KIND, slug, base, { enabled: editable && otherBase });
  const fromPending = draft === null && published === null && view?.pending != null;
  const diff = useDiff(KIND, slug, 0, 'pending', { enabled: editable && fromPending });

  const [initial, setInitial] = useState<Draft | null>(draft);
  useEffect(() => {
    // Cached data may be stale (e.g. from the skill page): wait for the refetch, or the first save
    // would start from an old version and hit a spurious conflict.
    if (initial || !view || artifact.isFetching) return;
    if (view.current !== null && view.version !== null) {
      setInitial({
        user,
        slug,
        baseVersion: view.version,
        message: '',
        files: filesOf({ ...view, current: view.current }),
        reupload: [],
      });
    } else if (view.pending === null) {
      const files = [textFile(ENTRY, t.template(slug))];
      setInitial({ user, slug, baseVersion: 0, message: '', files, reupload: [] });
    } else if (diff.data) {
      const { files, reupload } = filesFromPendingDiff(diff.data);
      setInitial({ user, slug, baseVersion: 0, message: '', files, reupload });
    }
  }, [initial, view, artifact.isFetching, diff.data, slug, user]);

  if (artifact.isError) {
    // Hidden and missing are the same to the UI.
    return isApiError(artifact.error) && artifact.error.status === 404 ? (
      <EmptyState title={kindText(KIND).notFound} />
    ) : (
      <ErrorAlert message={artifactErrorText(artifact.error)} />
    );
  }
  if (folders.isError) return <ErrorAlert message={artifactErrorText(folders.error)} />;
  if (view === undefined || folders.data === undefined) return <Skeleton className="h-64 w-full" />;
  if (archived) return <EmptyState title={t.archived} />;
  if (!rights.canPublish) return <EmptyState title={t.cannotPublish} />;
  if (diff.isError) return <ErrorAlert message={artifactErrorText(diff.error)} />;
  if (baseQuery.isError) return <ErrorAlert message={artifactErrorText(baseQuery.error)} />;
  const baseFiles = otherBase ? baseQuery.data?.files : base > 0 ? view.current?.files : [];
  if (!initial || baseFiles === undefined) return <Skeleton className="h-64 w-full" />;

  async function reload(): Promise<ArtifactView> {
    const result = await artifact.refetch();
    if (result.data === undefined) throw result.error;
    return result.data;
  }

  return (
    <SkillEditor
      slug={slug}
      initial={initial}
      baseFiles={baseFiles}
      restored={draft !== null}
      replacesPending={view.pending !== null}
      reload={reload}
    />
  );
}

/** `/skills/new`: the stored draft, or the `SKILL.md` template in `general` (else the first folder). */
function NewSkill({ user }: { user: string }) {
  const key = draftKey(KIND, 'new');
  const [draft] = useState(() => {
    const d = loadDraft(key, user);
    return d?.baseVersion === undefined ? d : null;
  });
  const folders = useFolders('all');
  const publishable = usePublishableFolders();
  if (folders.isError) return <ErrorAlert message={artifactErrorText(folders.error)} />;
  if (folders.data === undefined) return <Skeleton className="h-64 w-full" />;
  const fallback = publishable.find((f) => f.slug === 'general') ?? publishable[0];
  if (fallback === undefined) {
    return <EmptyState title={t.noFolders} description={t.noFoldersHint} />;
  }
  const folder = publishable.some((f) => f.slug === draft?.folder) ? draft?.folder : undefined;
  const initial: Draft = draft
    ? { ...draft, folder: folder ?? fallback.slug }
    : {
        user,
        slug: '',
        folder: fallback.slug,
        message: '',
        files: [textFile(ENTRY, t.template(''))],
        reupload: [],
      };
  return (
    <SkillEditor
      slug={undefined}
      initial={initial}
      baseFiles={[]}
      restored={draft !== null}
      folders={publishable}
    />
  );
}

/** `/skills/new` and `/skills/:slug/edit`. Drafts belong to the signed-in user. */
export function EditorPage() {
  const { slug } = useParams();
  const user = useAuth().me?.userId ?? '';
  return slug === undefined ? (
    <NewSkill key={user} user={user} />
  ) : (
    <EditSkill key={`${user}\n${slug}`} slug={slug} user={user} />
  );
}
