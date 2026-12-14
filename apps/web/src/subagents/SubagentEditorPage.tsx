import type { ArtifactView, FolderView } from '@mcp/contracts';
import { useEffect, useState } from 'react';
import { useParams } from 'react-router';
import { ENTRY_FILE } from '@/artifacts/kinds.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { CodeEditor } from '@/editor/CodeEditor.tsx';
import { ConflictCard } from '@/editor/ConflictCard.tsx';
import { clearDraft, draftKey, loadDraft, type Draft, type DraftFile } from '@/editor/draft.ts';
import { useEditableArtifact, useNewArtifact } from '@/editor/editableArtifact.tsx';
import { NewArtifactFields, Notice, SaveForm } from '@/editor/EditorParts.tsx';
import { filesFromPendingDiff } from '@/editor/pendingFiles.ts';
import { useArtifactSave, type Conflict } from '@/editor/saveOutcome.ts';
import { useEditorDraft } from '@/editor/useEditorDraft.ts';
import { strings } from '@/strings.ts';
import { SkillsField } from './SkillsField.tsx';
import {
  emptySubagentForm,
  isSubagentModel,
  MAX_DESCRIPTION,
  parseSubagentForm,
  serializeSubagentForm,
  SUBAGENT_MODELS,
  type SubagentForm,
} from './subagentMd.ts';
import { ToolsField, toolsMissing } from './ToolsField.tsx';

const KIND = 'subagent';
const ENTRY = ENTRY_FILE[KIND];
const MODEL_ITEMS = SUBAGENT_MODELS.map((m) => ({ value: m, label: m }));
const t = strings.subagentEditor;

type Mode = 'form' | 'raw';

const encoder = new TextEncoder();
const entryFile = (text: string): DraftFile => ({
  path: ENTRY,
  kind: 'text',
  text,
  size: encoder.encode(text).length,
});

/** A draft holding only `SUBAGENT.md` with `text`. */
const draftOf = (user: string, slug: string, baseVersion: number, text: string): Draft => ({
  user,
  slug,
  baseVersion,
  message: '',
  files: [entryFile(text)],
  reupload: [],
});

interface EditorProps {
  /** Undefined on the "new subagent" page. */
  slug: string | undefined;
  initial: Draft;
  restored: boolean;
  /** Folders to choose from on the "new subagent" page. */
  folders?: FolderView[];
  /** A pending version waits for review: the save replaces it. */
  replacesPending?: boolean;
  /** Reads the artifact again (after a version conflict). */
  reload?: () => Promise<ArtifactView>;
  /** Drops the edits and opens the latest version (after a version conflict). */
  onReload?: () => void;
}

/**
 * One `SUBAGENT.md`, edited as a form or as raw text. The text is what is saved: a form change
 * writes it anew, switching to the form parses it (and stays on Raw, saying why, when the server
 * would refuse it). The name is the slug.
 */
function SubagentEditor({
  slug,
  initial,
  restored,
  folders = [],
  replacesPending = false,
  reload,
  onReload,
}: EditorProps) {
  const isNew = slug === undefined;
  const key = draftKey(KIND, slug ?? 'new');

  const [start] = useState(() =>
    parseSubagentForm(initial.files.find((f) => f.path === ENTRY)?.text ?? '', { partial: true }),
  );
  const [text, setText] = useState(() => initial.files.find((f) => f.path === ENTRY)?.text ?? '');
  const [form, setForm] = useState<SubagentForm>(
    start.ok ? start.value : emptySubagentForm(slug ?? initial.slug),
  );
  const [mode, setMode] = useState<Mode>(start.ok ? 'form' : 'raw');
  const [switchError, setSwitchError] = useState(start.ok ? null : t.cannotSwitch(start.error));
  const [slugInput, setSlugInput] = useState(initial.slug);
  const [folderInput, setFolderInput] = useState(initial.folder ?? '');
  const [message, setMessage] = useState(initial.message);
  const [baseVersion, setBaseVersion] = useState(initial.baseVersion);

  const files = [entryFile(text)];
  const draft: Draft = {
    user: initial.user,
    slug: isNew ? slugInput : slug,
    ...(isNew && folderInput !== '' ? { folder: folderInput } : {}),
    ...(baseVersion === undefined ? {} : { baseVersion }),
    message,
    files,
    reupload: [],
  };
  const drafts = useEditorDraft(key, draft, restored);
  const {
    save,
    saving,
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

  // Counted in code points like the server (a textarea's maxLength counts UTF-16 units).
  const descriptionTooLong = Array.from(form.description).length > MAX_DESCRIPTION;

  function changed() {
    drafts.changed();
    setFormError(null);
  }

  function editForm(patch: Partial<SubagentForm>) {
    const next = { ...form, ...patch, name: isNew ? slugInput : slug };
    setForm(next);
    setText(serializeSubagentForm(next));
    changed();
  }

  function onSlugChange(next: string) {
    // The name follows the slug; raw text only while it is still the form's own text.
    if (mode === 'form' || text === serializeSubagentForm(form)) {
      const nextForm = { ...form, name: next };
      setForm(nextForm);
      setText(serializeSubagentForm(nextForm));
    }
    setSlugInput(next);
    setSlugError(null);
    changed();
  }

  function changeMode(next: Mode) {
    if (next === mode) return;
    setSwitchError(null);
    if (next === 'form' && text !== serializeSubagentForm(form)) {
      const parsed = parseSubagentForm(text, { partial: true });
      if (!parsed.ok) return setSwitchError(t.cannotSwitch(parsed.error));
      setForm(parsed.value);
    }
    setMode(next);
  }

  /** "Save over version N": the same text on top of N. */
  function overwrite(c: Conflict) {
    setConflict(null);
    setBaseVersion(c.latest);
    void save(files, c.latest);
  }

  function reloadLatest() {
    drafts.doneRef.current = true;
    clearDraft(key);
    onReload?.();
  }

  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-6">
      <h1 className="text-2xl font-semibold break-words">
        {isNew ? t.newTitle : t.editTitle(slug)}
      </h1>

      {conflict && (
        <ConflictCard
          kind={KIND}
          slug={slug}
          conflict={conflict}
          title={t.conflict(conflict.latest)}
          saving={saving}
          onOverwrite={() => overwrite(conflict)}
        >
          {onReload && (
            <Button variant="outline" disabled={saving} onClick={reloadLatest}>
              {t.reload}
            </Button>
          )}
        </ConflictCard>
      )}
      {replacesPending && <Notice>{strings.editor.replacesPending}</Notice>}
      {!drafts.draftKept && (
        <p role="status" className="text-sm text-destructive">
          {strings.editor.draftNotSaved}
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

      <Tabs value={mode} onValueChange={(v) => changeMode(v === 'raw' ? 'raw' : 'form')}>
        <TabsList aria-label={t.tabs}>
          <TabsTrigger value="form">{t.form}</TabsTrigger>
          <TabsTrigger value="raw">{t.raw}</TabsTrigger>
        </TabsList>
      </Tabs>
      {switchError && (
        <p role="alert" className="text-sm text-destructive">
          {switchError}
        </p>
      )}

      {mode === 'raw' ? (
        <CodeEditor
          value={text}
          onChange={(next) => {
            setText(next);
            changed();
          }}
          language="markdown"
          label={t.rawLabel}
        />
      ) : (
        <div className="flex flex-col gap-6">
          <div className="flex flex-col gap-2">
            <Label htmlFor="subagent-description">{t.description}</Label>
            <Textarea
              id="subagent-description"
              value={form.description}
              aria-invalid={descriptionTooLong || undefined}
              aria-describedby={
                descriptionTooLong
                  ? 'subagent-description-error subagent-description-hint'
                  : 'subagent-description-hint'
              }
              onChange={(e) => editForm({ description: e.target.value })}
            />
            <p id="subagent-description-hint" className="text-sm text-muted-foreground">
              {t.descriptionHint}
            </p>
            {descriptionTooLong && (
              <p id="subagent-description-error" role="alert" className="text-sm text-destructive">
                {t.descriptionTooLong(MAX_DESCRIPTION)}
              </p>
            )}
          </div>
          <div className="flex max-w-xs flex-col gap-2">
            <Label id="subagent-model-label">{t.model}</Label>
            <Select
              items={MODEL_ITEMS}
              value={form.model}
              onValueChange={(v) => {
                if (isSubagentModel(v)) editForm({ model: v });
              }}
            >
              <SelectTrigger aria-labelledby="subagent-model-label" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {MODEL_ITEMS.map((m) => (
                  <SelectItem key={m.value} value={m.value}>
                    {m.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <ToolsField value={form.tools} onChange={(tools) => editForm({ tools })} />
          <SkillsField value={form.skills} onChange={(skills) => editForm({ skills })} />
          <div className="flex flex-col gap-2">
            <h2 className="text-sm font-medium">{t.prompt}</h2>
            <CodeEditor
              value={form.body}
              onChange={(body) => editForm({ body })}
              language="markdown"
              label={t.prompt}
            />
          </div>
        </div>
      )}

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
        disabled={mode === 'form' && (toolsMissing(form.tools) || descriptionTooLong)}
        onSave={() => void save(files, baseVersion)}
      />

      {drafts.leaveDialog}
    </div>
  );
}

/**
 * `/subagents/:slug/edit`: the stored draft (from its own base version), else the current
 * `SUBAGENT.md`; with nothing published (Review Focus 1) `baseVersion` 0 and the text of the
 * pending version rebuilt from its diff, or a new form when there is none.
 */
function EditSubagent({ slug, user }: { slug: string; user: string }) {
  const key = draftKey(KIND, slug);
  // A draft without a base version belongs to the "new subagent" page.
  const [draft, setDraft] = useState(() => {
    const d = loadDraft(key, user);
    return d?.baseVersion === undefined ? null : d;
  });
  const { view, fetching, pendingDiff, blocked, reload } = useEditableArtifact(KIND, slug, {
    hasDraft: draft !== null,
    archivedText: t.archived,
  });
  const [initial, setInitial] = useState<Draft | null>(draft);
  // Bumped by "Reload" after a conflict: a fresh editor on the latest version.
  const [generation, setGeneration] = useState(0);

  useEffect(() => {
    // Cached data may be stale (e.g. from the subagent page): wait for the refetch, or the first
    // save would start from an old version and hit a spurious conflict.
    if (initial || !view || fetching) return;
    if (view.version !== null && view.entry !== null) {
      setInitial(draftOf(user, slug, view.version, view.entry.content));
    } else if (view.pending === null) {
      setInitial(draftOf(user, slug, 0, serializeSubagentForm(emptySubagentForm(slug))));
    } else if (pendingDiff) {
      const pending = filesFromPendingDiff(pendingDiff).files.find((f) => f.path === ENTRY);
      const text = pending?.text ?? serializeSubagentForm(emptySubagentForm(slug));
      setInitial(draftOf(user, slug, 0, text));
    }
  }, [initial, view, fetching, pendingDiff, slug, user]);

  if (blocked !== null || view === undefined) return blocked;
  if (!initial) return <Skeleton className="h-64 w-full" />;

  return (
    <SubagentEditor
      key={generation}
      slug={slug}
      initial={initial}
      restored={draft !== null && generation === 0}
      replacesPending={view.pending !== null}
      reload={reload}
      onReload={() => {
        setDraft(null);
        setInitial(null);
        setGeneration((g) => g + 1);
      }}
    />
  );
}

/** `/subagents/new`: the stored draft, or a new form in `general` (else the first folder). */
function NewSubagent({ user }: { user: string }) {
  const start = useNewArtifact(KIND, user, () => [
    entryFile(serializeSubagentForm(emptySubagentForm(''))),
  ]);
  if (start.blocked !== null) return start.blocked;
  return (
    <SubagentEditor
      slug={undefined}
      initial={start.initial}
      restored={start.restored}
      folders={start.folders}
    />
  );
}

/** `/subagents/new` and `/subagents/:slug/edit`. Drafts belong to the signed-in user. */
export function SubagentEditorPage() {
  const { slug } = useParams();
  const user = useAuth().me?.userId ?? '';
  return slug === undefined ? (
    <NewSubagent key={user} user={user} />
  ) : (
    <EditSubagent key={`${user}\n${slug}`} slug={slug} user={user} />
  );
}
