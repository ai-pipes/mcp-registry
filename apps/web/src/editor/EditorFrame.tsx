import type { ArtifactKind } from '@mcp/contracts';
import type { ReactNode, RefObject } from 'react';
import { artifactUrl, kindText } from '@/artifacts/kinds.ts';
import { BackLink } from '@/components/BackLink.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { frontMatterName } from '@/lib/frontMatter.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.editor;

export type Heir = RefObject<HTMLElement | null>;

/** The page around an editor, and around what stands in its place. */
export function EditorPageFrame({
  kind,
  slug,
  page,
  children,
}: {
  kind: ArtifactKind;
  /** Of the artifact that the page leads back to; undefined when there is none. */
  slug: string | undefined;
  /** Takes the focus of what goes: it stays whatever is shown in it. */
  page: RefObject<HTMLDivElement | null>;
  children: ReactNode;
}) {
  return (
    <div ref={page} tabIndex={-1} className="flex w-full flex-col gap-7 outline-none">
      <BackLink to={artifactUrl(kind, slug)}>
        {slug === undefined ? kindText(kind).title : <VisibleText text={slug} />}
      </BackLink>
      {children}
    </div>
  );
}

/** What is edited, and beside it what happens with it; on a phone one under the other. */
export function EditorFrame({
  kind,
  slug,
  bars,
  panel,
  children,
}: {
  kind: ArtifactKind;
  /** Undefined on a "new" page. */
  slug: string | undefined;
  /** `EditorBars` */
  bars: ReactNode;
  /** `PublishPanel` */
  panel: ReactNode;
  children: ReactNode;
}) {
  return (
    <>
      <PageHeader
        title={
          slug === undefined ? kindText(kind).create : <VisibleText text={t.editTitle(slug)} />
        }
        description={slug === undefined && t.about[kind]}
      />
      {bars}
      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_19.5rem]">
        <div className="flex min-w-0 flex-col gap-4">{children}</div>
        {panel}
      </div>
    </>
  );
}

/** The name of a new artifact, with its refusal under it. */
export function NameField({
  kind,
  value,
  onChange,
  error,
  locked,
}: {
  kind: ArtifactKind;
  value: string;
  onChange: (name: string) => void;
  error: string | null;
  /** Nothing can be edited (`EditorProps`). */
  locked: boolean;
}) {
  const id = `${kind}-name`;
  return (
    <section className={cn(CARD, 'flex flex-col gap-1.5 px-4 py-5 md:px-6')}>
      <Label htmlFor={id}>{t.slug}</Label>
      <Input
        id={id}
        value={value}
        readOnly={locked}
        maxLength={200}
        autoComplete="off"
        spellCheck={false}
        placeholder={t.namePlaceholder[kind]}
        aria-invalid={error !== null || undefined}
        aria-describedby={error === null ? `${id}-hint` : `${id}-error ${id}-hint`}
        onChange={(e) => onChange(e.target.value)}
      />
      <p id={`${id}-hint`} className="text-sm text-muted-foreground">
        {t.slugHint}
      </p>
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm wrap-anywhere text-destructive">
          <VisibleText text={error} />
        </p>
      )}
    </section>
  );
}

/** The card of the file that is edited, with its path above. */
export function EditedFile({ path, children }: { path: string; children: ReactNode }) {
  return (
    <section aria-label={visibleText(path)} className={CARD}>
      <h2 className="border-b px-4 py-2.5 font-mono text-[0.8125rem] font-medium wrap-anywhere md:px-6">
        <VisibleText text={path} />
      </h2>
      {children}
    </section>
  );
}

/** That the text gives another name than the page. A hint only: the server decides (`name_mismatch`). */
export function NameWarning({
  entry,
  text,
  name,
}: {
  /** The path of the entry file. */
  entry: string;
  /** Its text; undefined while the page does not have it. */
  text: string | undefined;
  /** '' while none is typed. */
  name: string;
}) {
  const given = text === undefined ? null : frontMatterName(text);
  return (
    <div role="status" className="text-sm wrap-anywhere text-destructive empty:absolute">
      {given !== null && name !== '' && given !== name && (
        <VisibleText text={t.nameMismatch(entry, given, name)} />
      )}
    </div>
  );
}
