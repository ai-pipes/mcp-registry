import type { ArtifactSummary } from '@mcp/contracts';
import type { RefObject } from 'react';
import { ItemRow } from '@/components/ItemRow.tsx';
import { Badge } from '@/components/ui/badge';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { InMySet } from '@/skillset/InMySet.tsx';
import type { MySet } from '@/skillset/useMySet.ts';
import { strings } from '@/strings.ts';
import { artifactUrl } from './kinds.ts';

const t = strings.artifacts.list;

/** One skill or subagent of a list. `mine` is only for skills: agents get no subagents. */
export function ArtifactRow({
  item: { kind, slug, name, description, status, folder, version, hasPending, updatedAt },
  mine,
  heir,
}: {
  item: ArtifactSummary;
  mine: MySet | undefined;
  /** Takes the focus of a button that goes. */
  heir: RefObject<HTMLElement | null>;
}) {
  const active = status === 'active';
  // The server has no name for what has neither a published version nor one that waits.
  const title = name || slug;
  return (
    <ItemRow
      to={artifactUrl(kind, slug)}
      name={title}
      beside={
        <>
          {!active && <Badge variant="secondary">{strings.artifacts.archivedBadge}</Badge>}
          {version === null &&
            (active && hasPending ? (
              <Badge variant="warning">{t.waits}</Badge>
            ) : (
              <Badge variant="outline">{t.notPublished}</Badge>
            ))}
        </>
      }
      description={description}
      facts={
        <>
          <span>
            <VisibleText text={folder.name} />
          </span>
          {version !== null && <span>{t.version(version)}</span>}
          <span>
            {t.updated}{' '}
            <time dateTime={updatedAt} title={formatDateTime(updatedAt)}>
              {formatShortDate(updatedAt)}
            </time>
          </span>
        </>
      }
    >
      {mine && active && version !== null && (
        <InMySet slug={slug} name={title} mine={mine} served heir={heir} />
      )}
    </ItemRow>
  );
}
