import type { FolderView } from '@mcp/contracts';
import { useState, type ReactNode, type RefObject } from 'react';
import { useClearFolderPolicy } from '@/api/artifactMutations.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { contentsOf, isEmpty, sameContents } from './folderContents.ts';
import { sameRules } from './policyModel.ts';
import { useRulesNow } from './useRulesNow.ts';

const t = strings.folderRules;

/** Its text is the whole message. */
class NotRemoved extends Error {}

/** What the folder without rules is, and what that changes. */
function consequences(
  { policy, status, counts }: FolderView,
  known: boolean,
  waiting: number | undefined,
): string {
  const says: string[] = [status === 'archived' ? t.removeHintArchived : t.removeHint];
  if (policy?.visibility.kind !== 'all') {
    const only = known ? t.onlySomeNow : t.onlySomeBefore;
    says.push(isEmpty(counts) ? only.empty : only.with(...contentsOf(counts)));
  }
  if (policy?.review === 'required' && waiting !== 0) says.push(t.waiting(waiting));
  return says.join(' ');
}

/** What somebody else changed since the question was asked, of what it speaks of. */
function changedSince(asked: FolderView, now: FolderView): string | undefined {
  if (!sameRules(asked.policy, now.policy)) return t.changedMeanwhile;
  const opens = now.policy?.visibility.kind !== 'all';
  return opens && !sameContents(asked.counts, now.counts) ? t.contentsMeanwhile : undefined;
}

/** Takes the folder's own rules away, after a question. The button is there while it has them. */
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
  const [open, setOpen] = useState(false);
  // The folder as it was when the question was opened.
  const [asked, setAsked] = useState(folder);
  // The rules are gone before the question closes: until then it says what was asked.
  const [sent, setSent] = useState<ReactNode>(null);
  const finalFocus = useReturnFocus(open, heir);
  const changed = changedSince(asked, folder);
  const text = (
    <>
      {/* There before what it says, or a screen reader may not tell it. */}
      <span role="status" className="block">
        {changed && <span className="block pb-2">{changed}</span>}
      </span>
      {consequences(folder, known, waiting)}
    </>
  );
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
        description={sent ?? text}
        confirmLabel={t.remove}
        destructive
        errorText={(e) => (e instanceof NotRemoved ? e.message : artifactErrorText(e))}
        finalFocus={finalFocus}
        onConfirm={async () => {
          const now = await check(folder.policy?.visibility.kind !== 'all');
          if (now !== 'same') throw new NotRemoved(t.notRemoved[now]);
          setSent(text);
          try {
            await clear.mutateAsync(undefined);
          } catch (e) {
            setSent(null);
            throw e;
          }
          notify.success(t.removed);
        }}
      />
    </>
  );
}
