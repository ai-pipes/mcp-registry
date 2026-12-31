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
import { isStale } from '@/reviews/reviewState.ts';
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
  noRejected: string | undefined;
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
  const sending = sendingBy(rules);
  // Replaced, it goes whatever it was made from.
  const follows = sending !== 'review' && isStale(view) ? waits.stale : waits.follows[sending];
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
      {[changing, follows].filter(Boolean).join(' ')}
    </Bar>
  );
}

type FromProps = EditorBarsProps & { view: ArtifactView; from: DraftFrom };

/**
 * Something newer than its base was published before the edit began. What is published later is told
 * of when the text is sent.
 */
const isOlder = ({ view: { version }, from, baseVersion }: FromProps) =>
  version !== null && baseVersion === version && from.baseVersion !== version;

/** That the text is not that of the published version, and when it is older than that one. */
function FromText(props: FromProps) {
  const { view, from } = props;
  const { version, pending, rejected } = view;
  let text: string = t.from.earlier[from.kind];
  if (from.versionId === pending?.id) text = t.from.waiting;
  // Also one that was still waiting when the edit began.
  else if (from.versionId === rejected?.id) text = t.from.rejected;
  return isOlder(props) ? `${text} ${t.from.older(from.baseVersion, version ?? 0)}` : text;
}

function FromActions(props: FromProps) {
  const { kind, view, from, locked, drafts, startOver, heir } = props;
  const { slug, version } = view;
  if (version === null) return null;
  return (
    <>
      {isOlder(props) && from.baseVersion > 0 && (
        <a
          className={buttonVariants({ variant: 'outline', size: 'sm' })}
          href={compareUrl(kind, slug, from.baseVersion, version)}
          target="_blank"
          rel="noopener noreferrer"
        >
          {t.from.compare(from.baseVersion, version)}
        </a>
      )}
      <HandOverButton
        heir={heir}
        variant="outline"
        disabled={locked}
        focusableWhenDisabled
        onClick={() => startOver(drafts, null)}
      >
        {t.from.instead(version)}
      </HandOverButton>
    </>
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
  const begun = view && from && { ...props, view, from };
  // The text on the page is the rejected one: the bar that tells of it says that too.
  const again = from?.versionId === view?.rejected?.id ? begun : undefined;
  return (
    // While it holds only the empty region at its end, it takes no room either.
    <div className="flex flex-col gap-3 has-[>:only-child:empty]:absolute">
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
          more={again && <FromText {...again} />}
          action={
            again ? (
              <FromActions {...again} />
            ) : (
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
      {noRejected && <Bar tone="info">{noRejected}</Bar>}
      {begun && !again && (
        <Bar tone="info" actions={<FromActions {...begun} />}>
          <FromText {...begun} />
        </Bar>
      )}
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
    </div>
  );
}
