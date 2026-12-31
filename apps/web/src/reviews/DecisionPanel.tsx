import type { ArtifactView, VersionView } from '@mcp/contracts';
import { CheckIcon, EyeIcon, UserIcon, type LucideIcon } from 'lucide-react';
import { useId, useRef, useState, type ReactNode, type RefObject } from 'react';
import type { useReview } from '@/api/artifactMutations.ts';
import { kindText } from '@/artifacts/kinds.ts';
import type { useFolderRights } from '@/artifacts/rights.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { CARD, PANEL_TITLE, Part } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { Textarea } from '@/components/ui/textarea';
import { useHandOverFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { codePoints } from '@/lib/text.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { isStale, type Decision } from './reviewState.ts';

const t = strings.reviews;
const d = t.decision;
const MAX_NOTE = 2000;

export interface DecisionPanelProps {
  view: ArtifactView;
  /** The version on the screen: what is decided is about this one. */
  pending: VersionView;
  decision: Decision;
  rights: Pick<ReturnType<typeof useFolderRights>, 'folder' | 'known' | 'coming'>;
  /** Kept by the page: it outlives the version it was begun for. */
  note: string;
  onNote: (note: string) => void;
  /** Whether the changes of this version are on the screen. */
  changes: 'shown' | 'coming' | 'failed';
  /** Why the server refused the last decision. */
  refusal: string | null;
  review: ReturnType<typeof useReview>;
  onDecide: (action: 'approve' | 'reject') => void;
  onWithdraw: () => void;
  /** Takes the focus when the panel goes. */
  heir: RefObject<HTMLElement | null>;
}

function Follows({ icon: Icon, children }: { icon: LucideIcon; children: string }) {
  return (
    <li className="flex items-start gap-2.5">
      <Icon aria-hidden className="mt-0.5 size-4 shrink-0" />
      <span className="min-w-0">{children}</span>
    </li>
  );
}

/** What follows from approving it, as far as the server tells. */
function Outcome({
  view,
  own,
  rights: { folder, known },
}: Pick<DecisionPanelProps, 'view' | 'rights'> & { own: boolean }) {
  const audience = view.version === null && known ? folder?.audience : undefined;
  return (
    <ul className="flex flex-col gap-3 text-[0.8125rem]">
      <Follows icon={CheckIcon}>{d.becomes[view.kind]((view.version ?? 0) + 1)}</Follows>
      {audience && <Follows icon={EyeIcon}>{d.audience[audience]}</Follows>}
      {own && <Follows icon={UserIcon}>{d.own}</Follows>}
    </ul>
  );
}

function DecideForm({
  own,
  stale,
  refusal,
  panel,
  pending,
  note,
  onNote,
  changes,
  review,
  onDecide,
}: Pick<DecisionPanelProps, 'pending' | 'note' | 'onNote' | 'changes' | 'review' | 'onDecide'> & {
  own: boolean;
  stale: boolean;
  refusal: ReactNode;
  panel: RefObject<HTMLElement | null>;
}) {
  const form = useRef<HTMLFormElement>(null);
  useHandOverFocus(form, panel);
  const [refused, setRefused] = useState(false);
  const whyNot = useId();
  const length = codePoints(note);
  const tooLong = length > MAX_NOTE;
  const author = own || pending.authorName === null ? undefined : visibleText(pending.authorName);
  const running = review.isPending ? review.variables.action : undefined;
  const unseen = !stale && changes === 'failed';
  const decide = (action: 'approve' | 'reject') => {
    if (tooLong) setRefused(true);
    else onDecide(action);
  };
  return (
    <form
      ref={form}
      className="flex flex-col gap-4"
      noValidate
      onSubmit={(e) => e.preventDefault()}
    >
      <Field
        label={author === undefined ? d.note : d.noteFor(author)}
        hint={d.noteHint(Math.max(0, MAX_NOTE - length), author)}
        error={refused && tooLong ? t.noteTooLong : undefined}
      >
        {({ id, invalid, describedBy }) => (
          <Textarea
            id={id}
            className="min-h-28"
            aria-invalid={invalid}
            aria-describedby={describedBy}
            value={note}
            placeholder={d.notePlaceholder}
            onChange={(e) => {
              onNote(e.target.value);
              setRefused(false);
            }}
          />
        )}
      </Field>
      {refusal}
      <div className="flex flex-wrap gap-2.5">
        <Button
          disabled={review.isPending || stale || changes !== 'shown'}
          focusableWhenDisabled
          aria-describedby={unseen || stale ? whyNot : undefined}
          onClick={() => decide('approve')}
        >
          {running === 'approve' ? t.approving : t.approve}
        </Button>
        <Button
          variant="outline"
          className="text-destructive"
          disabled={review.isPending}
          focusableWhenDisabled
          onClick={() => decide('reject')}
        >
          {running === 'reject' ? t.rejecting : t.reject}
        </Button>
      </div>
      {(unseen || stale) && (
        <p id={whyNot} className="text-[0.8125rem] text-muted-foreground">
          {unseen ? d.unseen : t.page.justReject}
        </p>
      )}
    </form>
  );
}

/** Who decides on the version of the person who reads the page. */
function whoDecides(view: ArtifactView, { folder, known }: DecisionPanelProps['rights']): string {
  const { yoursWaits } = d;
  if (isStale(view)) return yoursWaits.nobody;
  if (!folder || !known) return yoursWaits.someone;
  return folder.review === 'none' ? yoursWaits.administrator : yoursWaits.reviewer(folder.name);
}

/** Beside the changes of a version: what the person can do about it, and what follows. */
export function DecisionPanel(props: DecisionPanelProps) {
  const { view, decision, rights, refusal, onWithdraw, heir } = props;
  const panel = useRef<HTMLElement>(null);
  const title = useId();
  const alert = refusal !== null && <ErrorAlert message={<VisibleText text={refusal} />} />;
  const frame = (name: string, content: ReactNode) => (
    <Part
      ref={panel}
      heir={heir}
      aria-labelledby={title}
      className={cn(CARD, 'flex flex-col gap-4 px-4 py-5 md:px-6 lg:sticky lg:top-24')}
    >
      <h2 id={title} className={PANEL_TITLE}>
        {name}
      </h2>
      {content}
    </Part>
  );
  const told = (name: string, text: string, action?: ReactNode) =>
    frame(
      name,
      <>
        <p className="wrap-anywhere text-muted-foreground">
          <VisibleText text={text} />
        </p>
        {alert}
        {action}
      </>,
    );

  if (rights.coming) {
    return frame(
      d.title,
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-40 w-full" />
      </div>,
    );
  }
  if (decision.may === 'nothing') {
    return told(d.none, d.noneWhy[decision.why](kindText(view.kind).one));
  }
  if (decision.may === 'withdraw') {
    return told(
      d.yours,
      whoDecides(view, rights),
      <HandOverButton
        heir={panel}
        size="default"
        variant="outline"
        className="self-start text-destructive"
        onClick={onWithdraw}
      >
        {strings.artifacts.pending.withdraw}
      </HandOverButton>,
    );
  }
  if (decision.may === 'read') {
    const { administrator, reviewer } = d.readsHint;
    const unreviewed = rights.known && rights.folder?.review === 'none';
    return told(d.reads, unreviewed ? administrator : reviewer);
  }
  const stale = decision.approve === 'stale';
  return frame(
    d.title,
    <>
      {!stale && <Outcome view={view} own={decision.own} rights={rights} />}
      <DecideForm {...props} own={decision.own} stale={stale} refusal={alert} panel={panel} />
    </>,
  );
}
