import type { ArtifactKind } from '@mcp/contracts';
import { compareUrl } from '@/artifacts/kinds.ts';
import { Bar } from '@/components/Bar.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { buttonVariants } from '@/components/ui/button';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import type { Heir } from './EditorFrame.tsx';
import type { Conflict } from './saveOutcome.ts';

const t = strings.editor;

/** "Someone else published meanwhile": the changes in a new tab, sending over them, or giving up. */
export function ConflictCard({
  kind,
  slug,
  conflict,
  sending,
  locked,
  onOverwrite,
  onDrop,
  heir,
}: {
  kind: ArtifactKind;
  slug: string;
  conflict: Conflict;
  /** What the main button does (`sendingBy`). */
  sending: keyof typeof t.send;
  /** No action is offered now. */
  locked: boolean;
  onOverwrite: () => void;
  onDrop: () => void;
  heir: Heir;
}) {
  const { base, latest, missing } = conflict;
  return (
    <div role="alert">
      <Bar
        tone="destructive"
        title={t.conflict(latest)}
        actions={
          <>
            {/* A new tab: the edits on this page stay as they are. */}
            <a
              className={buttonVariants({ variant: 'outline', size: 'sm' })}
              href={compareUrl(kind, slug, base, latest)}
              target="_blank"
              rel="noopener noreferrer"
            >
              {t.viewChanges}
            </a>
            <HandOverButton
              heir={heir}
              disabled={locked}
              focusableWhenDisabled
              onClick={onOverwrite}
            >
              {t.send[sending].over(latest)}
            </HandOverButton>
            <HandOverButton
              heir={heir}
              variant="ghost"
              className="text-destructive hover:text-destructive"
              disabled={locked}
              focusableWhenDisabled
              onClick={onDrop}
            >
              {t.drop.text}
            </HandOverButton>
          </>
        }
      >
        {t.conflictHint}
        {missing.length > 0 && (
          <span className="block text-destructive">
            {t.conflictMissing(latest, missing.map(visibleText))}
          </span>
        )}
      </Bar>
    </div>
  );
}
