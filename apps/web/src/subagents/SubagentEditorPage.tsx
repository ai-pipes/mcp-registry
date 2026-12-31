import { useRef, useState } from 'react';
import { useParams } from 'react-router';
import { ENTRY_FILE } from '@/artifacts/kinds.ts';
import { useFolderRules } from '@/artifacts/rights.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { CodeEditor } from '@/editor/CodeEditor.tsx';
import { draftKey, textFile, type Draft } from '@/editor/draft.ts';
import { EditArtifact, NewArtifact, type EditorProps } from '@/editor/editableArtifact.tsx';
import { EditorBars } from '@/editor/EditorBars.tsx';
import { EditedFile, EditorFrame, NameField, NameWarning } from '@/editor/EditorFrame.tsx';
import { FolderFact, FolderField, PublishPanel } from '@/editor/PublishPanel.tsx';
import { useArtifactSave, type Conflict } from '@/editor/saveOutcome.ts';
import { useEditorDraft } from '@/editor/useEditorDraft.ts';
import { codePoints } from '@/lib/text.ts';
import { cn } from '@/lib/utils.ts';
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
import { ToolsField, toolsMissing, type TypedTool } from './ToolsField.tsx';

const KIND = 'subagent';
const ENTRY = ENTRY_FILE[KIND];
const MODEL_ITEMS = SUBAGENT_MODELS.map((m) => ({
  value: m,
  label: strings.subagent.models[m],
}));
const t = strings.subagentEditor;

type Mode = 'form' | 'raw';

const template = (slug: string) => serializeSubagentForm(emptySubagentForm(slug));

/**
 * One `SUBAGENT.md`, edited as a form or as text. The text is what is sent: a change of the form
 * writes it anew, opening the form only reads it, and a text that the form cannot show stays open
 * with the reason. The form writes the name of the page.
 */
function SubagentEditor({
  initial,
  restored,
  startOver,
  switching,
  noRejected,
  heir,
  view,
  reload,
  folders = [],
}: EditorProps) {
  const slug = view?.slug;
  const isNew = slug === undefined;

  const [start] = useState(() => {
    const text = initial.files.find((f) => f.path === ENTRY)?.text ?? '';
    return { text, parsed: parseSubagentForm(text, { partial: true }) };
  });
  const { parsed } = start;
  const [text, setText] = useState(start.text);
  const [form, setForm] = useState<SubagentForm>(
    parsed.ok ? parsed.value : emptySubagentForm(slug ?? initial.slug),
  );
  const [mode, setMode] = useState<Mode>(parsed.ok ? 'form' : 'raw');
  const [unreadable, setUnreadable] = useState(parsed.ok ? null : parsed.error);
  const [toolsBefore, setToolsBefore] = useState(initial.toolsBefore ?? []);
  const [typed, setTyped] = useState<TypedTool>({ text: initial.typedTool ?? '', error: null });
  const [slugInput, setSlugInput] = useState(initial.slug);
  const [folderInput, setFolderInput] = useState(initial.folder ?? '');
  const [message, setMessage] = useState(initial.message);
  const [baseVersion, setBaseVersion] = useState(initial.baseVersion);
  const [from, setFrom] = useState(initial.from);
  const description = useRef<HTMLTextAreaElement>(null);
  const anotherTool = useRef<HTMLInputElement>(null);

  const name = isNew ? slugInput : slug;
  const files = [textFile(ENTRY, text)];
  const draft: Draft = {
    user: initial.user,
    slug: name,
    ...(isNew && folderInput !== '' ? { folder: folderInput } : {}),
    ...(baseVersion === undefined ? {} : { baseVersion }),
    message,
    files,
    reupload: [],
    ...(from === undefined ? {} : { from }),
    ...(typed.text === '' ? {} : { typedTool: typed.text }),
    ...(toolsBefore.length === 0 ? {} : { toolsBefore }),
  };
  const rules = useFolderRules(isNew ? folderInput : view?.folder.slug);
  const drafts = useEditorDraft(draftKey(KIND, slug), draft, restored);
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

  // What is typed while it is sent, or while another text is fetched in its place, would be lost.
  const locked = saving || switching;
  // Counted in code points like the server (a textarea's maxLength counts UTF-16 units).
  const descriptionTooLong = codePoints(form.description) > MAX_DESCRIPTION;
  const noTools = toolsMissing(form.tools);

  function changed() {
    drafts.changed();
    setFormError(null);
  }

  function editForm(patch: Partial<SubagentForm>) {
    const next = { ...form, ...patch, name };
    setForm(next);
    setText(serializeSubagentForm(next));
    changed();
  }

  function onSlugChange(next: string) {
    // The name follows the page; in the text only while it is still the form's own.
    if (mode === 'form' || text === serializeSubagentForm(form)) {
      const renamed = { ...form, name: next };
      setForm(renamed);
      setText(serializeSubagentForm(renamed));
    }
    setSlugInput(next);
    setSlugError(null);
    changed();
  }

  /** A tool that is typed and not added would be lost: the field says so and takes the focus. */
  function toolNotAdded(): boolean {
    if (mode !== 'form' || form.tools === null || typed.text.trim() === '') return false;
    setTyped({ ...typed, error: t.toolNotAdded });
    anotherTool.current?.focus();
    return true;
  }

  /** Whether the form holds what cannot be sent; the focus goes there, where the reason is. */
  function stopped(): boolean {
    if (mode === 'form' && descriptionTooLong) {
      description.current?.focus();
      return true;
    }
    if (mode === 'form' && noTools) {
      anotherTool.current?.focus();
      return true;
    }
    return toolNotAdded();
  }

  function changeMode(next: Mode) {
    if (next === mode) return;
    if (next === 'raw' && toolNotAdded()) return;
    if (next === 'form' && text !== serializeSubagentForm(form)) {
      const read = parseSubagentForm(text, { partial: true });
      if (!read.ok) return setUnreadable(read.error);
      setForm(read.value);
    }
    setUnreadable(null);
    setMode(next);
  }

  /** "Send over version N": the same text on top of N. */
  function overwrite({ latest }: Conflict) {
    if (stopped()) return;
    // The person has decided on what was published since: the text is no longer older than that.
    const over = from && { from: { ...from, baseVersion: latest } };
    setConflict(null);
    setBaseVersion(latest);
    setFrom(over?.from);
    void save(files, latest, over);
  }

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
            noRejected={noRejected}
            restored={restored}
            reupload={[]}
            conflict={conflict}
            onOverwrite={overwrite}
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
            disabled={mode === 'form' && (noTools || descriptionTooLong)}
            onSave={() => {
              if (!stopped()) void save(files, baseVersion);
            }}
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
        <Tabs
          value={mode}
          onValueChange={(v) => changeMode(v === 'raw' ? 'raw' : 'form')}
          className="gap-4"
        >
          <TabsList variant="default" aria-label={t.tabs}>
            <TabsTrigger value="form">{t.form}</TabsTrigger>
            <TabsTrigger value="raw">{t.raw}</TabsTrigger>
          </TabsList>
          {unreadable !== null && (
            <p role="alert" className="text-sm wrap-anywhere text-destructive">
              <VisibleText text={t.cannotSwitch(unreadable)} />
            </p>
          )}
          <NameWarning entry={ENTRY} text={text} name={name} />
          {/* What is in a view takes the focus, not the view. */}
          <TabsContent value="raw" tabIndex={-1} className="min-w-0">
            <EditedFile path={ENTRY}>
              <CodeEditor
                value={text}
                readOnly={locked}
                onChange={(next) => {
                  setText(next);
                  setUnreadable(null);
                  changed();
                }}
                language="markdown"
                label={t.rawLabel}
              />
            </EditedFile>
          </TabsContent>
          <TabsContent value="form" tabIndex={-1} className="flex min-w-0 flex-col gap-4">
            <div className={cn(CARD, 'flex flex-col gap-6 px-4 py-5 md:px-6')}>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="subagent-description">{t.description}</Label>
                <Textarea
                  ref={description}
                  id="subagent-description"
                  className="min-h-22"
                  value={form.description}
                  readOnly={locked}
                  placeholder={t.descriptionPlaceholder}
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
                  <p
                    id="subagent-description-error"
                    role="alert"
                    className="text-sm text-destructive"
                  >
                    {t.descriptionTooLong(MAX_DESCRIPTION)}
                  </p>
                )}
              </div>
              <div className="flex flex-col items-start gap-1.5">
                <Label id="subagent-model-label">{t.model}</Label>
                <Select
                  items={MODEL_ITEMS}
                  value={form.model}
                  readOnly={locked}
                  onValueChange={(v) => {
                    if (isSubagentModel(v)) editForm({ model: v });
                  }}
                >
                  <SelectTrigger aria-labelledby="subagent-model-label">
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
              <ToolsField
                value={form.tools}
                before={toolsBefore}
                onChange={(tools) => {
                  if (tools === null) setToolsBefore(form.tools ?? []);
                  // A refusal of what is typed may have been about the choice.
                  setTyped({ ...typed, error: null });
                  editForm({ tools });
                }}
                typed={typed}
                onType={(next) => {
                  setTyped(next);
                  if (next.text !== typed.text) changed();
                }}
                input={anotherTool}
                locked={locked}
              />
              <SkillsField
                value={form.skills}
                onChange={(skills) => editForm({ skills })}
                locked={locked}
              />
            </div>
            <section aria-label={t.prompt} className={CARD}>
              <h2 className={cn(PANEL_TITLE, 'border-b px-4 py-3 md:px-6')}>{t.prompt}</h2>
              <CodeEditor
                value={form.body}
                readOnly={locked}
                onChange={(body) => editForm({ body })}
                language="markdown"
                label={t.prompt}
              />
            </section>
          </TabsContent>
        </Tabs>
      </EditorFrame>
      {drafts.leaveDialog}
    </>
  );
}

/** `/subagents/new` and `/subagents/:slug/edit`. Drafts belong to the signed-in user. */
export function SubagentEditorPage() {
  const { slug } = useParams();
  const user = useAuth().me?.userId ?? '';
  const common = { kind: KIND, user, template } as const;
  return slug === undefined ? (
    <NewArtifact key={user} {...common}>
      {(start) => <SubagentEditor {...start} />}
    </NewArtifact>
  ) : (
    <EditArtifact key={`${user}\n${slug}`} slug={slug} {...common}>
      {(start) => <SubagentEditor {...start} />}
    </EditArtifact>
  );
}
