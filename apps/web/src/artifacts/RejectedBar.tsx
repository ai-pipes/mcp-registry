import type { ArtifactView } from '@mcp/contracts';
import type { ReactNode } from 'react';
import { Bar } from '@/components/Bar.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatShortDate } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';

const t = strings.artifacts.rejected;

/**
 * To its author: who rejected their version, when and why; nothing without one. The server decides
 * how long it is told of.
 */
export function RejectedBar({
  view: { rejected, version },
  published = false,
  more,
  action,
}: {
  view: ArtifactView;
  /** Say also what became of what is published: only for a `view` that is not out of date. */
  published?: boolean;
  /** Under it. */
  more?: ReactNode;
  action: ReactNode;
}): ReactNode {
  if (!rejected) return null;
  const { reviewerName, rejectedAt, reviewNote } = rejected;
  const day = formatShortDate(rejectedAt);
  const note = reviewNote?.trim() ?? '';
  return (
    <Bar
      title={reviewerName === null ? t.unknown(day) : t.by(visibleText(reviewerName), day)}
      actions={action}
    >
      {note === '' ? (
        t.noNote
      ) : (
        <span className="whitespace-pre-line">
          “<VisibleText text={note} />”
        </span>
      )}
      {published && ` ${version === null ? t.nothingPublished : t.publishedStays}`}
      {more && <span className="block">{more}</span>}
    </Bar>
  );
}
