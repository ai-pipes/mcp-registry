import type { FolderView } from '@mcp/contracts';
import { useState, type RefObject } from 'react';
import { useClearFolderPolicy } from '@/api/artifactMutations.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { contentsOf, isEmpty } from './folderContents.ts';
import { useRulesNow } from './useRulesNow.ts';

const t = strings.folderRules;

/** Its text is the whole message. */
class NotRemoved extends Error {}

/** What the folder without rules is, and what that changes. */
function consequences({ policy, status, counts }: FolderView, waiting: number | undefined): string {
  const says: string[] = [status === 'archived' ? t.removeHintArchived : t.removeHint];
  if (policy?.visibility.kind !== 'all') {
    says.push(isEmpty(counts) ? t.onlySomeNow : t.onlySomeNowWith(...contentsOf(counts)));
  }
  if (policy?.review === 'required' && waiting !== 0) says.push(t.waiting(waiting));
  return says.join(' ');
}

/** Takes the folder's own rules away, after a question. The button is there while it has them. */
export function RemoveRules({
  folder,
  waiting,
  heir,
}: {
  folder: FolderView;
  /** How many versions wait for review in the folder; undefined: not known. */
  waiting: number | undefined;
  /** Takes the focus of the button, which goes with the rules. */
  heir: RefObject<HTMLElement | null>;
}) {
  const clear = useClearFolderPolicy(folder.slug);
  const check = useRulesNow(folder);
  const [open, setOpen] = useState(false);
  // The rules are gone before the question closes: until then it says what was asked.
  const [asked, setAsked] = useState<string | null>(null);
  const finalFocus = useReturnFocus(open, heir);
  const text = consequences(folder, waiting);
  return (
    <>
      {folder.ownPolicy === true && (
        <HandOverButton
          heir={heir}
          variant="ghost"
          className="text-destructive hover:text-destructive"
          onClick={() => {
            setAsked(null);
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
        description={asked ?? text}
        confirmLabel={t.remove}
        destructive
        errorText={(e) => (e instanceof NotRemoved ? e.message : artifactErrorText(e))}
        finalFocus={finalFocus}
        onConfirm={async () => {
          const now = await check();
          if (now === 'changed') throw new NotRemoved(t.notRemoved);
          if (now === 'unknown') throw new NotRemoved(t.notCheckedRemoved);
          setAsked(text);
          try {
            await clear.mutateAsync(undefined);
          } catch (e) {
            setAsked(null);
            throw e;
          }
          notify.success(t.removed);
        }}
      />
    </>
  );
}
