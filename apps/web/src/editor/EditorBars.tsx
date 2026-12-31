import type { ArtifactKind, ArtifactView, FolderView, VersionView } from '@mcp/contracts';
import { XIcon } from 'lucide-react';
import { useState } from 'react';
import { compareUrl } from '@/artifacts/kinds.ts';
import { RejectedBar } from '@/artifacts/RejectedBar.tsx';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { Bar } from '@/components/Bar.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { buttonVariants } from '@/components/ui/button';
import { formatShortDate } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { ConflictCard } from './ConflictCard.tsx';
import type { DraftFrom } from './draft.ts';
import type { StartOver } from './editableArtifact.tsx';
import type { Heir } from './EditorFrame.tsx';
import { sendingBy } from './PublishPanel.tsx';
import type { Conflict } from './saveOutcome.ts';
import type { EditorDraft } from './useEditorDraft.ts';

const t = strings.editor;

export interface EditorBarsProps {
  kind: ArtifactKind;
  /** The artifact as it is now; undefined on a "new" page. */
  view: ArtifactView | undefined;
  /** Of its folder (`useFolderRules`). */
  rules: FolderView | undefined;
  /** What the text on the page began with: `Draft.from` and `Draft.baseVersion`. */
  from: DraftFrom | undefined;
  baseVersion: number | undefined;
  /** `EditorStart.noRejected` */
  noRejected: keyof typeof t.noRejected | undefined;
  /** The text on the page comes from a stored draft. */
  restored: boolean;
  reupload: string[];
  conflict: Conflict | null;
  onOverwrite: (conflict: Conflict) => void;
  /** Nothing can be edited: no action of a bar is offered now. */
  locked: boolean;
  drafts: EditorDraft;
  startOver: StartOver;
  /** Takes the focus of a button that goes with its bar. */
  heir: Heir;
}

/** Whose version waits, and since when. */
function whoseWaits({ authorId, authorName, createdAt }: VersionView, me: string | undefined) {
  const day = formatShortDate(createdAt);
  if (authorId === me) return t.waits.own(day);
  return authorName === null ? t.waits.unknown(day) : t.waits.of(visibleText(authorName), day);
}

/** The version that waits, and what sending this text does to it. */
function WaitingBar({
  view,
  pending,
  rules,
  from,
  baseVersion = 0,
  locked,
  drafts,
  startOver,
  heir,
}: EditorBarsProps & { view: ArtifactView; pending: VersionView }) {
  const { me } = useAuth();
  const { waits } = t;
  const same = from?.versionId === pending.id;
  let changing: string = waits.anotherText;
  if (same) changing = waits.itsText;
  else if (!from && baseVersion > 0) {
    changing = waits.version(baseVersion, baseVersion === view.version);
  }
  return (
    <Bar
      title={whoseWaits(pending, me?.userId)}
      actions={
        !same && (
          <HandOverButton
            heir={heir}
            variant="outline"
            disabled={locked}
            focusableWhenDisabled
            onClick={() => startOver(drafts, 'waiting')}
          >
            {waits.goOn}
          </HandOverButton>
        )
      }
    >
      {[changing, waits.follows[sendingBy(rules)]].filter(Boolean).join(' ')}
    </Bar>
  );
}

/** That the text is not that of the published version, and when it is older than that one. */
function FromBar({
  kind,
  view,
  from,
  baseVersion,
  locked,
  drafts,
  startOver,
  heir,
}: EditorBarsProps & { view: ArtifactView; from: DraftFrom }) {
  const { slug, version, pending, rejected } = view;
  let text: string = t.from.earlier[from.kind];
  if (from.versionId === pending?.id) text = t.from.waiting;
  // Also one that was still waiting when the edit began.
  else if (from.versionId === rejected?.id) text = t.from.rejected;
  // When something newer than the base is published, sending says so itself.
  const older = version !== null && baseVersion === version && from.baseVersion !== version;
  return (
    <Bar
      tone="info"
      actions={
        <>
          {older && from.baseVersion > 0 && (
            <a
              className={buttonVariants({ variant: 'outline', size: 'sm' })}
              href={compareUrl(kind, slug, from.baseVersion, version)}
              target="_blank"
              rel="noopener noreferrer"
            >
              {t.from.compare(from.baseVersion, version)}
            </a>
          )}
          {version !== null && (
            <HandOverButton
              heir={heir}
              variant="outline"
              disabled={locked}
              focusableWhenDisabled
              onClick={() => startOver(drafts, null)}
            >
              {t.from.instead(version)}
            </HandOverButton>
          )}
        </>
      }
    >
      {text}
      {older && ` ${t.from.older(from.baseVersion, version)}`}
    </Bar>
  );
}

function ReuploadBar({ paths, stored, heir }: { paths: string[]; stored: boolean; heir: Heir }) {
  const [dismissed, setDismissed] = useState(false);
  if (paths.length === 0 || dismissed) return null;
  return (
    <Bar
      title={t.reuploadTitle}
      actions={
        <HandOverButton
          heir={heir}
          variant="ghost"
          size="icon-sm"
          aria-label={t.dismiss}
          title={t.dismiss}
          onClick={() => setDismissed(true)}
        >
          <XIcon aria-hidden />
        </HandOverButton>
      }
    >
      {paths.map(visibleText).join(', ')}
      <span className="block">
        {stored && `${t.reuploadBrowser} `}
        {t.reuploadMissing}
      </span>
    </Bar>
  );
}

/** Above an editor, the most pressing first: what to know before sending the text. */
export function EditorBars(props: EditorBarsProps) {
  const {
    kind,
    view,
    rules,
    from,
    noRejected,
    restored,
    reupload,
    conflict,
    locked,
    drafts,
    heir,
  } = props;
  const { startOver, onOverwrite } = props;
  const pending = view?.pending ?? null;
  // Only its author and those who review are told of a version that waits.
  const mayWait =
    view !== undefined && !pending && rules?.review === 'required' && !rules.canReview;
  return (
    <>
      {conflict && view && (
        <ConflictCard
          kind={kind}
          slug={view.slug}
          conflict={conflict}
          sending={sendingBy(rules)}
          locked={locked}
          onOverwrite={() => onOverwrite(conflict)}
          onDrop={() => startOver(drafts)}
          heir={heir}
        />
      )}
      {view?.rejected && (
        <RejectedBar
          view={view}
          action={
            from?.versionId !== view.rejected.id && (
              <HandOverButton
                heir={heir}
                variant="outline"
                disabled={locked}
                focusableWhenDisabled
                onClick={() => startOver(drafts, 'rejected')}
              >
                {t.waits.goOn}
              </HandOverButton>
            )
          }
        />
      )}
      {view && pending && <WaitingBar {...props} view={view} pending={pending} />}
      {mayWait && <Bar tone="info">{t.waits.maybe}</Bar>}
      {noRejected && <Bar tone="info">{t.noRejected[noRejected]}</Bar>}
      {view && from && <FromBar {...props} view={view} from={from} />}
      {restored && (
        <div role="status">
          <Bar
            tone="info"
            actions={
              <HandOverButton
                heir={heir}
                variant="outline"
                disabled={locked}
                focusableWhenDisabled
                onClick={() => startOver(drafts)}
              >
                {t.drop.them}
              </HandOverButton>
            }
          >
            {t.draftRestored}
          </Bar>
        </div>
      )}
      <ReuploadBar paths={reupload} stored={restored && !from} heir={heir} />
      {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
      <div role="status" className="empty:absolute">
        {!drafts.draftKept && <Bar tone="destructive">{t.draftNotSaved}</Bar>}
      </div>
    </>
  );
}
