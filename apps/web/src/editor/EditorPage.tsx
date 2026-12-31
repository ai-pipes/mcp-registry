import type { ManifestFile } from '@mcp/contracts';
import { useState, type ReactNode } from 'react';
import { useParams } from 'react-router';
import { fileUrl, useArtifactText } from '@/api/artifacts.ts';
import { api } from '@/api/client.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ENTRY_FILE } from '@/artifacts/kinds.ts';
import { useFolderRules } from '@/artifacts/rights.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { CARD } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { frontMatterName } from '@/lib/frontMatter.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { CodeEditor } from './CodeEditor.tsx';
import { draftKey, textFile, type Draft, type DraftFile } from './draft.ts';
import { EditArtifact, NewArtifact, type EditStart, type NewStart } from './editableArtifact.tsx';
import { EditorBars } from './EditorBars.tsx';
import { EditorFrame, NameField } from './EditorFrame.tsx';
import { FilesPanel } from './FilesPanel.tsx';
import { FolderFact, FolderField, PublishPanel } from './PublishPanel.tsx';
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
  locked,
}: {
  slug: string | undefined;
  file: DraftFile;
  version: number | undefined;
  locked: boolean;
  onChange: (text: string) => void;
}) {
  const fetchBase =
    file.text === undefined && slug !== undefined && version !== undefined && version > 0;
  const base = useArtifactText(KIND, slug ?? '', file.path, version, { enabled: fetchBase });
  const text = file.text ?? base.data;
  if (text === undefined) {
    if (base.isError) return <ErrorAlert message={artifactErrorText(base.error)} />;
    return <Skeleton className="h-80 w-full rounded-none" />;
  }
  return (
    <CodeEditor
      value={text}
      readOnly={locked}
      onChange={onChange}
      language={file.path.endsWith('.md') ? 'markdown' : 'text'}
      label={t.editorLabel(visibleText(file.path))}
    />
  );
}

/** The content of a file, or why there is no editor for it. */
function FilePanel({
  slug,
  file,
  baseFiles,
  version,
  onChange,
  locked,
}: {
  slug: string | undefined;
  file: DraftFile;
  baseFiles: ManifestFile[];
  version: number | undefined;
  locked: boolean;
  onChange: (text: string) => void;
}) {
  const { path, kind, text } = file;
  let body: ReactNode;
  if (kind === 'upload') {
    body = <p className="px-4 py-5 text-muted-foreground md:px-6">{t.uploadedFile}</p>;
  } else if (
    kind === 'kept' &&
    text === undefined &&
    baseFiles.find((b) => b.path === path)?.binary !== false
  ) {
    body = <p className="px-4 py-5 text-muted-foreground md:px-6">{t.notEditable}</p>;
  } else {
    body = (
      <FileEditor
        key={path}
        slug={slug}
        file={file}
        version={version}
        locked={locked}
        onChange={onChange}
      />
    );
  }
  return (
    <section aria-label={visibleText(path)} className={CARD}>
      <h2 className="border-b px-4 py-2.5 font-mono text-[0.8125rem] font-medium wrap-anywhere md:px-6">
        <VisibleText text={path} />
      </h2>
      {body}
    </section>
  );
}

/** What was given up of `EditStart` on a "new" page, and the other way round, is not there. */
type EditorProps = Omit<EditStart, 'view' | 'reload'> &
  Partial<Pick<EditStart, 'view' | 'reload'> & Pick<NewStart, 'folders'>>;

function SkillEditor({
  initial,
  baseFiles: initialBaseFiles,
  restored,
  startOver,
  switching,
  heir,
  view,
  reload,
  folders = [],
}: EditorProps) {
  const slug = view?.slug;
  const isNew = slug === undefined;
  const key = draftKey(KIND, slug);

  const [slugInput, setSlugInput] = useState(initial.slug);
  const [folderInput, setFolderInput] = useState(initial.folder ?? '');
  const [message, setMessage] = useState(initial.message);
  const [files, setFiles] = useState<DraftFile[]>(initial.files);
  const [baseVersion, setBaseVersion] = useState(initial.baseVersion);
  const [baseFiles, setBaseFiles] = useState(initialBaseFiles);
  const [reupload, setReupload] = useState(initial.reupload);
  const [from, setFrom] = useState(initial.from);
  const [began, setBegan] = useState(
    () => initial.began ?? [...initial.files.map((f) => f.path), ...initial.reupload],
  );
  const [selected, setSelected] = useState<string>(ENTRY);

  const draft: Draft = {
    user: initial.user,
    slug: isNew ? slugInput : slug,
    ...(isNew && folderInput !== '' ? { folder: folderInput } : {}),
    ...(baseVersion === undefined ? {} : { baseVersion }),
    message,
    files,
    reupload,
    ...(from === undefined ? {} : { from }),
    began,
  };
  const rules = useFolderRules(isNew ? folderInput : view?.folder.slug);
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

  // What is typed while it is sent, or while another text is fetched in its place, would be lost.
  const locked = saving || switching;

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
    const last = added.at(-1);
    if (last) setSelected(last.path);
    changed();
  }

  function removeFile(path: string) {
    setFiles((prev) => prev.filter((f) => f.path !== path));
    if (selected === path) setSelected(ENTRY);
    changed();
  }

  /**
   * "Send over version N": the same set on top of N. Kept paths N no longer has are sent as text
   * read from the base version; binary ones cannot be, so they are listed and nothing is sent.
   * Files N added are kept; files we removed stay removed, and so do those the page asks to upload
   * again: it says that what is sent goes without them.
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
      const known = new Set([...files.map((f) => f.path), ...meta.keys(), ...began, ...reupload]);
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
    // The person has decided on what was published since: the text is no longer older than that.
    const over = {
      began: [...new Set([...began, ...latestPaths])],
      ...(from && { from: { ...from, baseVersion: c.latest } }),
    };
    setConflict(null);
    setFiles(next);
    setBaseVersion(c.latest);
    setBaseFiles(c.latestFiles);
    setBegan(over.began);
    setFrom(over.from);
    await save(next, c.latest, over);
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

  return (
    <>
      <EditorFrame
        kind={KIND}
        slug={slug}
        bars={
          <EditorBars
            kind={KIND}
            view={view}
            rules={rules}
            from={from}
            baseVersion={baseVersion}
            restored={restored}
            reupload={reupload}
            conflict={conflict}
            onOverwrite={(c) => void overwrite(c)}
            locked={locked}
            drafts={drafts}
            startOver={startOver}
            heir={heir}
          />
        }
        panel={
          <PublishPanel
            kind={KIND}
            slug={slug}
            folder={
              view ? (
                <FolderFact name={view.folder.name} />
              ) : (
                <FolderField
                  folders={folders}
                  value={folderInput}
                  onChange={(v) => {
                    setFolderInput(v);
                    setFolderError(null);
                    changed();
                  }}
                  error={folderError}
                  locked={locked}
                />
              )
            }
            rules={rules}
            message={message}
            onMessageChange={(v) => {
              setMessage(v);
              changed();
            }}
            formError={formError}
            saving={saving}
            locked={locked}
            onSave={() => void save(files, baseVersion)}
          />
        }
      >
        {isNew && (
          <NameField
            kind={KIND}
            value={slugInput}
            onChange={onSlugChange}
            error={slugError}
            locked={locked}
          />
        )}
        <div className="grid items-start gap-4 md:grid-cols-[12.25rem_minmax(0,1fr)]">
          <FilesPanel
            files={files}
            baseFiles={baseFiles}
            entry={ENTRY}
            selected={current?.path}
            onSelect={setSelected}
            onAdd={addFile}
            onUpload={uploadFiles}
            onRemove={removeFile}
            locked={locked}
          />
          <div className="flex min-w-0 flex-col gap-3">
            {current && (
              <FilePanel
                slug={slug}
                file={current}
                baseFiles={baseFiles}
                version={baseVersion}
                locked={locked}
                onChange={(text) => setFileText(current.path, text)}
              />
            )}
            <div role="status" className="text-sm wrap-anywhere text-destructive empty:absolute">
              {nameMismatch !== null && <VisibleText text={nameMismatch} />}
            </div>
          </div>
        </div>
      </EditorFrame>
      {drafts.leaveDialog}
    </>
  );
}

/** `/skills/new` and `/skills/:slug/edit`. Drafts belong to the signed-in user. */
export function EditorPage() {
  const { slug } = useParams();
  const user = useAuth().me?.userId ?? '';
  const common = { kind: KIND, user, template: t.template } as const;
  return slug === undefined ? (
    <NewArtifact key={user} {...common}>
      {(start) => <SkillEditor {...start} />}
    </NewArtifact>
  ) : (
    <EditArtifact key={`${user}\n${slug}`} slug={slug} {...common}>
      {(start) => <SkillEditor {...start} />}
    </EditArtifact>
  );
}
