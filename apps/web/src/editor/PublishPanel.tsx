import type { ArtifactKind, FolderView } from '@mcp/contracts';
import { CheckIcon, EyeIcon, type LucideIcon } from 'lucide-react';
import { useId, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { FolderSelect } from '@/artifacts/FolderSelect.tsx';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Facts } from '@/components/Facts.tsx';
import { Field } from '@/components/Field.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { codePoints } from '@/lib/text.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

/** The server's bound on a change message, in code points. */
const MAX_MESSAGE = 2000;
const FOLDER = 'editor-folder';
const t = strings.editor;

/** What the button does; `save` promises nothing while the rules of the folder are not known. */
export const sendingBy = (rules: FolderView | undefined): 'publish' | 'review' | 'save' => {
  if (rules === undefined) return 'save';
  return rules.review === 'required' ? 'review' : 'publish';
};

/** The folder of an artifact that is there: Move changes it, not the editor. */
export function FolderFact({ name }: { name: string }) {
  return <Facts facts={[[t.folder, <VisibleText key="folder" text={name} />]]} />;
}

/** The folder of a new artifact, with its refusal under it. */
export function FolderField({
  folders,
  value,
  onChange,
  error,
  locked,
}: {
  folders: FolderView[];
  /** '' while none is chosen. */
  value: string;
  onChange: (slug: string) => void;
  error: string | null;
  /** Nothing can be edited. */
  locked: boolean;
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label id={`${FOLDER}-label`}>{t.folder}</Label>
      <FolderSelect
        folders={folders}
        value={value || null}
        readOnly={locked}
        onChange={onChange}
        labelledBy={`${FOLDER}-label`}
        invalid={error !== null || undefined}
        describedBy={error === null ? `${FOLDER}-rules` : `${FOLDER}-error ${FOLDER}-rules`}
      />
      {error !== null && (
        <p id={`${FOLDER}-error`} role="alert" className="text-sm wrap-anywhere text-destructive">
          <VisibleText text={error} />
        </p>
      )}
    </div>
  );
}

function Rule({ icon: Icon, children }: { icon: LucideIcon; children: string }) {
  return (
    <li className="flex items-start gap-2.5">
      <Icon aria-hidden className="mt-0.5 size-4 shrink-0" />
      <span className="min-w-0">{children}</span>
    </li>
  );
}

/** Who will see it and whether it is reviewed, as far as the server tells. */
function Rules({ kind, rules }: { kind: ArtifactKind; rules: FolderView | undefined }) {
  const isAdmin = useAuth().me?.role === 'admin';
  const reviewed = isAdmin ? t.folderReviewAll : t.folderReview;
  return (
    // There before its text, or a screen reader may not tell what a choice of a folder means.
    <div id={`${FOLDER}-rules`} aria-live="polite" className="empty:absolute">
      {rules && (
        <ul className="flex flex-col gap-3 text-[0.8125rem]">
          {rules.audience && <Rule icon={EyeIcon}>{t.folderAudience[rules.audience]}</Rule>}
          <Rule icon={CheckIcon}>
            {rules.review === 'required' ? reviewed : t.folderAtOnce[kind]}
          </Rule>
        </ul>
      )}
    </div>
  );
}

export interface PublishPanelProps {
  kind: ArtifactKind;
  /** Undefined on a "new" page. */
  slug: string | undefined;
  /** `FolderField` or `FolderFact` */
  folder: ReactNode;
  /** Of the folder, while they are surely the latest (`useFolderRules`). */
  rules: FolderView | undefined;
  message: string;
  onMessageChange: (message: string) => void;
  formError: string | null;
  saving: boolean;
  /** Nothing can be edited or sent; true with `saving` in any case. */
  locked?: boolean;
  /** Sending is not offered yet (e.g. a field the server would refuse). */
  disabled?: boolean;
  onSave: () => void;
}

/**
 * Where it goes and what happens then, the author's words (counted in code points like the server,
 * so no `maxLength`, which counts UTF-16 units), the form's refusal, and the button.
 */
export function PublishPanel({
  kind,
  slug,
  folder,
  rules,
  message,
  onMessageChange,
  formError,
  saving,
  locked = saving,
  disabled = false,
  onSave,
}: PublishPanelProps) {
  const title = useId();
  const [refused, setRefused] = useState(false);
  const length = codePoints(message);
  const tooLong = length > MAX_MESSAGE;
  const send = t.send[sendingBy(rules)];
  const off = saving || locked || disabled;
  return (
    <form
      aria-labelledby={title}
      className={cn(CARD, 'flex flex-col gap-4 px-4 py-5 md:px-6 lg:sticky lg:top-24')}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        if (off) return;
        if (tooLong) setRefused(true);
        else onSave();
      }}
    >
      <h2 id={title} className={PANEL_TITLE}>
        {send.button}
      </h2>
      {folder}
      <Rules kind={kind} rules={rules} />
      <Field
        label={t.message}
        hint={t.messageHint(Math.max(0, MAX_MESSAGE - length), rules?.review === 'required')}
        error={refused && tooLong ? t.messageTooLong : undefined}
      >
        {({ id, invalid, describedBy }) => (
          <Textarea
            id={id}
            className="min-h-28"
            aria-invalid={invalid}
            aria-describedby={describedBy}
            value={message}
            readOnly={saving || locked}
            placeholder={slug === undefined ? t.messagePlaceholderNew : t.messagePlaceholder}
            onChange={(e) => {
              onMessageChange(e.target.value);
              setRefused(false);
            }}
          />
        )}
      </Field>
      {formError !== null && <ErrorAlert message={<VisibleText text={formError} />} />}
      <div className="flex flex-wrap gap-2.5">
        <Button type="submit" disabled={off} focusableWhenDisabled>
          {saving ? send.running : send.button}
        </Button>
        <Link to={artifactUrl(kind, slug)} className={buttonVariants({ variant: 'ghost' })}>
          {t.cancel}
        </Link>
      </div>
    </form>
  );
}
