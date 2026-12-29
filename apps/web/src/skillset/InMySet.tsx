import { FolderIcon, LockIcon, PlusIcon } from 'lucide-react';
import type { ReactNode, RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Held } from '@/components/ItemRow.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { reasonsOf, removable } from './reasons.ts';
import { useMySkill } from './useMySkill.ts';
import type { MySet } from './useMySet.ts';

const t = strings.artifacts.list.mine;
const own = strings.skillSet.page;

const ROW = 'flex flex-wrap items-center gap-x-3.5 gap-y-1';
const SMALL = 'text-[0.8125rem] text-muted-foreground';

/** Whether the person's agents get the skill, and the way to change it. */
export function InMySet({
  slug,
  name,
  mine: { set, choices, known },
  served,
  heir,
  onPage = false,
}: {
  slug: string;
  name: string;
  mine: MySet;
  /**
   * It is active, published and in a folder that is not archived. Agents do not get any other: then
   * there is only what the person added, to be taken back.
   */
  served: boolean;
  /** Takes the focus of a button that goes. */
  heir: RefObject<HTMLElement | null>;
  /** On the page of the skill, not in a list: larger, and with a way to undo an adding that changes nothing. */
  onPage?: boolean;
}): ReactNode {
  const { add, remove, undoAdding, busy } = useMySkill();
  const entry = served ? set.find((e) => e.slug === slug) : undefined;
  const added = choices.skills.includes(slug);
  if (!entry && (served ? !known : !added)) return null;

  const shown = visibleText(name);
  const button = {
    heir,
    size: onPage ? 'default' : 'sm',
    disabled: busy,
    focusableWhenDisabled: true,
  } as const;
  const reasons = entry && reasonsOf(entry, choices, known);
  if (entry && reasons && reasons.length > 0 && !removable(reasons)) {
    const held = reasons.includes('required') ? (
      <Held icon={LockIcon}>{t.required}</Held>
    ) : (
      <Held icon={FolderIcon}>
        <VisibleText text={t.from(entry.folder.name)} />
      </Held>
    );
    if (!onPage || !added) return held;
    return (
      <div className={ROW}>
        {held}
        <span className={SMALL}>{own.alsoAdded}</span>
        <HandOverButton
          {...button}
          variant="ghost"
          aria-label={own.undoAddingAria(shown)}
          onClick={() => void undoAdding(slug)}
        >
          {own.undoAdding}
        </HandOverButton>
      </div>
    );
  }
  const removes = entry !== undefined || added;
  return (
    <div className={ROW}>
      {entry ? (
        <StatusLabel tone="success">{t.get}</StatusLabel>
      ) : (
        added && <span className={SMALL}>{own.reasons.added}</span>
      )}
      {reasons?.length !== 0 && (
        // One button for both, so that it keeps the focus when it changes.
        <HandOverButton
          {...button}
          variant={removes ? 'ghost' : onPage ? 'default' : 'outline'}
          aria-label={removes ? t.removeAria(shown) : t.addAria(shown)}
          onClick={() => void (removes ? remove : add)(slug)}
        >
          {!removes && <PlusIcon aria-hidden />}
          {removes ? t.remove : t.add}
        </HandOverButton>
      )}
    </div>
  );
}
