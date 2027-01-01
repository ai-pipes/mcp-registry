import type { ServerView } from '@mcp/contracts';
import { RefreshCwIcon } from 'lucide-react';
import type { RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Monogram } from '@/components/Monogram.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime, formatShortDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';
import { serverHost, serverState } from './serverList.ts';
import { ServerStateLabel } from './ServerStateLabel.tsx';

const t = strings.servers.page;

export function SyncTime({ iso }: { iso: string }) {
  return (
    <time dateTime={iso} title={formatDateTime(iso)} className="whitespace-nowrap">
      {formatShortDateTime(iso)}
    </time>
  );
}

function Facts({
  server: { url, slug, protocolVersion, lastSyncAt, lastSyncError },
  known,
}: {
  server: ServerView;
  known: boolean;
}) {
  const facts: [name: string, value: string][] = [
    [t.address, serverHost(url)],
    [t.prefix, slug],
  ];
  if (protocolVersion !== undefined) facts.push([t.protocol, protocolVersion]);
  return (
    <span className="mt-3 flex flex-wrap gap-x-4.5 gap-y-1.5 text-[0.8125rem] tracking-normal">
      {facts.map(([name, value]) => (
        <span key={name}>
          {name}{' '}
          <code className="font-mono wrap-anywhere">
            <VisibleText text={value} />
          </code>
        </span>
      ))}
      <span>
        {lastSyncAt ? (
          <>
            {/* The API has the time of the last attempt only. */}
            {lastSyncError ? t.toolsTried : t.toolsUpdated} <SyncTime iso={lastSyncAt} />
          </>
        ) : (
          known && t.toolsNever
        )}
      </span>
    </span>
  );
}

/** The top of the page of a server: what it is, how it is, and the update of its tools. */
export function ServerHead({
  server,
  known,
  updating,
  onUpdate,
  heir,
}: {
  server: ServerView;
  /** It is not out of date; otherwise an update may have been made since. */
  known: boolean;
  updating: boolean;
  onUpdate: () => void;
  heir: RefObject<HTMLElement | null>;
}) {
  return (
    <PageHeader
      title={
        <span className="flex flex-wrap items-center gap-x-3.5 gap-y-2">
          <Monogram name={server.name} className="tracking-normal" />
          <span className="min-w-0 wrap-anywhere">
            <VisibleText text={server.name} />
          </span>{' '}
          <span className="inline-flex tracking-normal">
            {(known || serverState(server) !== 'notUpdated') && (
              <ServerStateLabel server={server} />
            )}
          </span>
        </span>
      }
      description={
        <>
          <span className="wrap-anywhere">
            <VisibleText text={server.description} />
          </span>
          <Facts server={server} known={known} />
        </>
      }
      actions={
        // The gateway does not update a server that is off.
        server.status === 'active' && (
          <HandOverButton
            heir={heir}
            size="default"
            variant="outline"
            disabled={updating}
            focusableWhenDisabled
            onClick={onUpdate}
          >
            <RefreshCwIcon aria-hidden />
            {updating ? t.updating : t.update}
          </HandOverButton>
        )
      }
    />
  );
}
