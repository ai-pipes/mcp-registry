import type { FolderView } from '@mcp/contracts';
import { useRef, useState, type RefObject } from 'react';
import { useClearFolderPolicy } from '@/api/artifactMutations.ts';
import { isOutdated } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { OpensAlert } from '@/artifacts/OpensAlert.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { useStillHere } from '@/lib/useStillHere.ts';
import { strings } from '@/strings.ts';
import { contentsOf, isEmpty, sameContents, waitingText } from './folderContents.ts';
import { sameRules } from './policyModel.ts';
import { useOpeningTick } from './useOpeningTick.ts';
import { useRulesNow } from './useRulesNow.ts';

const t = strings.folderRules;

/** Its text says why. */
class NotRemoved extends Error {}

const opensIt = ({ policy }: FolderView): boolean => policy?.visibility.kind !== 'all';

/** What the folder without rules is, and what becomes of the versions that wait. */
function consequences(folder: FolderView, waiting: number | undefined): string {
  const says: string[] = [folder.status === 'archived' ? t.removeHintArchived : t.removeHint];
  if (folder.policy?.review === 'required') says.push(waitingText(waiting));
  return says.join(' ');
}

/** What somebody else changed since the question was asked, of what it speaks of. */
function changedSince(asked: FolderView, now: FolderView, tickGone: boolean): string | undefined {
  if (!sameRules(asked.policy, now.policy)) return t.changedMeanwhile;
  if (tickGone) return t.tickGone;
  return opensIt(now) && !sameContents(asked.counts, now.counts) ? t.contentsMeanwhile : undefined;
}

/**
 * Takes the folder's own rules away, after a question; with a tick when that opens the folder. The button is there while it has them.
 */
export function RemoveRules({
  folder,
  known,
  waiting,
  heir,
}: {
  folder: FolderView;
  /** The folder is not out of date. */
  known: boolean;
  /** How many versions wait for review in the folder; undefined: not known. */
  waiting: number | undefined;
  /** Takes the focus of the button, which goes with the rules. */
  heir: RefObject<HTMLElement | null>;
}) {
  const clear = useClearFolderPolicy(folder.slug);
  const check = useRulesNow(folder);
  const stillHere = useStillHere();
  const [open, setOpen] = useState(false);
  // The folder as it was when the question was opened.
  const [asked, setAsked] = useState(folder);
  // The rules are gone before the question closes: until then it says what was asked.
  const [sent, setSent] = useState<{ folder: FolderView; known: boolean } | null>(null);
  const shown = sent ?? { folder, known };
  const { counts } = shown.folder;
  const opens = opensIt(shown.folder);
  const { ticked, gone, tick } = useOpeningTick(opens, counts);
  const finalFocus = useReturnFocus(open, heir);
  const body = useRef<HTMLDivElement>(null);
  const changed = changedSince(asked, shown.folder, gone);
  const nothing = isEmpty(counts);
  const text = shown.known ? t.opens : t.opensBefore;
  return (
    <>
      {folder.ownPolicy === true && (
        <HandOverButton
          heir={heir}
          variant="ghost"
          // On a phone it stands under the text, and its own text begins where that does.
          className="text-destructive hover:text-destructive max-sm:-ml-3.5"
          onClick={() => {
            setAsked(folder);
            setSent(null);
            tick(false);
            setOpen(true);
          }}
        >
          {t.remove}
        </HandOverButton>
      )}
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title={visibleText(t.removeTitle(folder.name))}
        description={
          <>
            {/* There before what it says, or a screen reader may not tell it. */}
            <span role="status" className="block">
              {changed && <span className="block pb-2">{changed}</span>}
            </span>
            {consequences(shown.folder, waiting)}
          </>
        }
        disabled={opens && !ticked}
        confirmLabel={t.remove}
        destructive
        errorTitle={(e) => (e instanceof NotRemoved ? t.notRemoved.title : undefined)}
        errorText={(e) => (e instanceof NotRemoved ? e.message : artifactErrorText(e))}
        finalFocus={finalFocus}
        onConfirm={async () => {
          const now = await check(opens);
          if (!stillHere()) return;
          if (now === 'rules' || now === 'folder') tick(false);
          if (now !== 'same') throw new NotRemoved(t.notRemoved[now]);
          setSent({ folder, known });
          try {
            await clear.mutateAsync({ revision: folder.revision });
          } catch (e) {
            const why = isOutdated(e) ? await check(opens) : undefined;
            setSent(null);
            if (why === undefined) throw e;
            tick(false);
            throw new NotRemoved(t.notRemoved[why === 'same' ? 'folder' : why]);
          }
          notify.success(t.removed);
        }}
      >
        {/* Holds the focus of the tick when the question goes. */}
        <div ref={body} tabIndex={-1} className="outline-none empty:absolute">
          {opens && (
            <OpensAlert
              title={nothing ? t.opensTitleEmpty : t.opensTitle}
              text={nothing ? text.empty : text.with(...contentsOf(counts))}
              label={nothing ? t.confirmEmpty : t.confirm}
              confirmed={ticked}
              onConfirmed={tick}
              heir={body}
            />
          )}
        </div>
      </ConfirmDialog>
    </>
  );
}
