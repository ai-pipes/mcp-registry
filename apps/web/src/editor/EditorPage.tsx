import type { ArtifactView, FolderView, ManifestFile } from '@mcp/contracts';
import { XIcon } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useParams } from 'react-router';
import { fileUrl, useArtifactText, useVersion } from '@/api/artifacts.ts';
import { api } from '@/api/client.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ENTRY_FILE } from '@/artifacts/kinds.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { frontMatterName } from '@/lib/frontMatter.ts';
import { strings } from '@/strings.ts';
import { CodeEditor } from './CodeEditor.tsx';
import { ConflictCard } from './ConflictCard.tsx';
import { NewArtifactFields, Notice, SaveForm } from './EditorParts.tsx';
import { draftKey, textFile, type Draft, type DraftFile } from './draft.ts';
import {
  loadEditDraft,
  NewArtifact,
  useEditableArtifact,
  useStartingDiff,
  type OpenArtifactProps,
} from './editableArtifact.tsx';
import { FilesPanel } from './FilesPanel.tsx';
import { filesFromPendingDiff } from './pendingFiles.ts';
import { useArtifactSave, type Conflict } from './saveOutcome.ts';
import { useEditorDraft } from './useEditorDraft.ts';

const KIND = 'skill';
const ENTRY = ENTRY_FILE[KIND];
const t = strings.editor;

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
  const key = draftKey(KIND, slug);

  const [slugInput, setSlugInput] = useState(initial.slug);
  const [folderInput, setFolderInput] = useState(initial.folder ?? '');
  const [message, setMessage] = useState(initial.message);
  const [files, setFiles] = useState<DraftFile[]>(initial.files);
  const [baseVersion, setBaseVersion] = useState(initial.baseVersion);
  const [baseFiles, setBaseFiles] = useState(initialBaseFiles);
  const [reupload, setReupload] = useState(initial.reupload);
  const [reuploadDismissed, setReuploadDismissed] = useState(false);
  const [selected, setSelected] = useState<string>(ENTRY);

  const draft: Draft = {
    user: initial.user,
    slug: isNew ? slugInput : slug,
    ...(isNew && folderInput !== '' ? { folder: folderInput } : {}),
    ...(baseVersion === undefined ? {} : { baseVersion }),
    message,
    files,
    reupload,
  };
  const drafts = useEditorDraft(key, draft, restored);
  const {
    save,
    saving,
    setSaving,
    slugError,
    setSlugError,
    folderError,
    setFolderError,
    formError,
    setFormError,
    conflict,
    setConflict,
  } = useArtifactSave({
    kind: KIND,
    slug,
    drafts,
    created: t.created,
    slugTaken: t.slugTaken,
    reload,
  });

  function changed() {
    drafts.changed();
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
            if (f.text !== undefined) return textFile(f.path, f.text);
            // Sent as the base version's bytes, not as decoded text: `text()` would drop a BOM
            // and replace invalid UTF-8.
            const blob = await api.getBlob(fileUrl(KIND, slug, f.path, c.base));
            const file = new File([blob], f.path.slice(f.path.lastIndexOf('/') + 1));
            return { path: f.path, kind: 'upload', file, size: blob.size };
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
  // A hint only: the server decides (`name_mismatch`).
  const entryText = files.find((f) => f.path === ENTRY)?.text;
  const entryName = entryText === undefined ? null : frontMatterName(entryText);
  const expectedName = isNew ? slugInput : slug;
  const nameMismatch =
    entryName !== null && expectedName !== '' && entryName !== expectedName
      ? t.nameMismatch(entryName, expectedName)
      : null;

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
        <ConflictCard
          kind={KIND}
          slug={slug}
          conflict={conflict}
          title={t.conflict(conflict.latest)}
          saving={saving}
          onOverwrite={() => void overwrite(conflict)}
        />
      )}

      {replacesPending && <Notice>{t.replacesPending}</Notice>}
      {reupload.length > 0 && !reuploadDismissed && (
        <div className="flex items-start justify-between gap-2 rounded-md border bg-muted px-3 py-2 text-sm">
          <p>{t.reupload(reupload.join(', '))}</p>
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={t.dismiss}
            onClick={() => setReuploadDismissed(true)}
          >
            <XIcon aria-hidden />
          </Button>
        </div>
      )}
      {nameMismatch && (
        <p role="status" className="text-sm text-destructive">
          {nameMismatch}
        </p>
      )}
      {!drafts.draftKept && (
        <p role="status" className="text-sm text-destructive">
          {t.draftNotSaved}
        </p>
      )}

      {isNew && (
        <NewArtifactFields
          kind={KIND}
          folders={folders}
          folder={folderInput}
          onFolderChange={(v) => {
            setFolderInput(v);
            setFolderError(null);
            changed();
          }}
          folderError={folderError}
          slug={slugInput}
          onSlugChange={onSlugChange}
          slugError={slugError}
          slugHint={t.slugHint}
        />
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

      <SaveForm
        kind={KIND}
        slug={slug}
        message={message}
        onMessageChange={(v) => {
          setMessage(v);
          changed();
        }}
        formError={formError}
        saving={saving}
        onSave={() => void save(files, baseVersion)}
      />

      {drafts.leaveDialog}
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

/** `/skills/:slug/edit`. "Archived" is told before "cannot publish". */
function EditSkill({ slug, user }: { slug: string; user: string }) {
  const { view, blocked, ...rest } = useEditableArtifact(KIND, slug, t.archived);
  if (blocked !== null || view === undefined) return blocked;
  return <OpenSkill slug={slug} user={user} view={view} {...rest} />;
}

/**
 * Starts the editor from the stored draft (from its own base version), else the current version;
 * with nothing published (Review Focus 1) `baseVersion` 0 and the files of the pending version
 * rebuilt from its diff, or the template when there is none. What it reads for that no longer
 * matters once the editor is open.
 */
function OpenSkill({ slug, user, view, fetching, reload }: OpenArtifactProps) {
  const [draft] = useState(() => loadEditDraft(KIND, slug, user));
  const [start, setStart] = useState<Pick<EditorProps, 'initial' | 'baseFiles'> | null>(null);
  // A draft from an older version: that version's manifest tells which kept files are binary.
  const draftBase = draft?.baseVersion ?? 0;
  const otherBase = draftBase > 0 && draftBase !== view.version;
  const base = useVersion(KIND, slug, draftBase, { enabled: start === null && otherBase });
  const pendingDiff = useStartingDiff(view, { enabled: start === null && draft === null });

  useEffect(() => {
    if (start) return;
    if (draft) {
      const manifest = otherBase ? base.data?.files : view.current?.files;
      const baseFiles = draftBase > 0 ? manifest : [];
      if (baseFiles) setStart({ initial: draft, baseFiles });
      return;
    }
    // Cached data may be stale (e.g. from the skill page): wait for the refetch, or the first save
    // would start from an old version and hit a spurious conflict.
    if (fetching) return;
    const empty = { user, slug, message: '', reupload: [] };
    if (view.current !== null && view.version !== null) {
      const files = filesOf({ ...view, current: view.current });
      setStart({
        initial: { ...empty, baseVersion: view.version, files },
        baseFiles: view.current.files,
      });
    } else if (view.pending === null) {
      const files = [textFile(ENTRY, t.template(slug))];
      setStart({ initial: { ...empty, baseVersion: 0, files }, baseFiles: [] });
    } else if (pendingDiff.data) {
      const pending = filesFromPendingDiff(pendingDiff.data);
      setStart({ initial: { ...empty, baseVersion: 0, ...pending }, baseFiles: [] });
    }
  }, [start, draft, draftBase, otherBase, base.data, view, fetching, pendingDiff.data, slug, user]);

  if (start === null) {
    const error = base.error ?? pendingDiff.error;
    if (error !== null) return <ErrorAlert message={artifactErrorText(error)} />;
    return <Skeleton className="h-64 w-full" />;
  }
  return (
    <SkillEditor
      slug={slug}
      {...start}
      restored={draft !== null}
      replacesPending={view.pending !== null}
      reload={reload}
    />
  );
}

/** `/skills/new`: the stored draft, or the `SKILL.md` template. */
function NewSkill({ user }: { user: string }) {
  return (
    <NewArtifact kind={KIND} user={user} files={() => [textFile(ENTRY, t.template(''))]}>
      {(start) => <SkillEditor slug={undefined} baseFiles={[]} {...start} />}
    </NewArtifact>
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
