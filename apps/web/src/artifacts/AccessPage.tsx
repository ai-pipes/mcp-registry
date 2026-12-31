import type { ArtifactAccess, ArtifactKind, ArtifactView } from '@mcp/contracts';
import { useRef } from 'react';
import { Link, useParams } from 'react-router';
import { useArtifactAccess } from '@/api/artifacts.ts';
import { ListAlert } from '@/components/ListAlert.tsx';
import { Panel, PANEL_ALERT, PanelLoading } from '@/components/Panel.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { put, useAddress } from '@/lib/address.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { ArtifactFrame, ArtifactGate } from './ArtifactFrame.tsx';
import { artifactErrorText } from './errors.ts';
import { GivenOut } from './GivenOut.tsx';
import { PersonCheck } from './PersonCheck.tsx';
import { RuleRows } from './RuleRows.tsx';

const t = strings.artifactAccess;

function Rules({
  kind,
  access: { folder, people, status, published },
  known,
}: {
  kind: ArtifactKind;
  access: ArtifactAccess;
  known: boolean;
}) {
  const says = known ? { ...t, alsoUnpublished: t.unpublished } : t.noteBefore;
  const notes: string[] = [];
  if (folder.status === 'archived') notes.push(says.folderArchived);
  else if (status === 'archived') notes.push(says.archived);
  if (!published) notes.push(notes.length > 0 ? says.alsoUnpublished : says.unpublished);
  let from = '';
  if (folder.ownPolicy) from = `${t.fromPolicy(folder.name)} `;
  else if (known) from = `${t.fromDefault(folder.name)} `;
  return (
    <>
      <RuleRows
        of={kind}
        policy={folder.policy}
        people={people}
        known={known}
        archived={folder.status === 'archived' || status === 'archived'}
        note={notes.length > 0 ? notes.join(' ') : undefined}
      />
      <p className="border-t px-4 py-3.5 text-[0.8125rem] wrap-anywhere text-muted-foreground md:px-6">
        <VisibleText text={`${from}${t.admins}`} />
      </p>
    </>
  );
}

function Access({ view }: { view: ArtifactView }) {
  const { kind, slug } = view;
  const page = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLElement>(null);
  const { params, change } = useAddress();
  // Apart from the answer about a person: when one of them fails, the other stays.
  const access = useLoaded(useArtifactAccess(kind, slug));
  const { data, failure } = access;
  const known = access.known !== undefined;
  return (
    <div ref={page} tabIndex={-1} className="flex flex-col gap-4 outline-none">
      <PersonCheck
        artifact={view}
        user={params.get('user') || undefined}
        onUser={(id) =>
          change((p) => put(p, 'user', id ?? ''), { replace: true, preventScrollReset: true })
        }
      />
      <Panel
        title={t.title}
        ref={panel}
        heir={page}
        action={
          data && (
            <Link
              to={`/admin/folders/${encodeURIComponent(data.folder.slug)}`}
              className={buttonVariants({ variant: 'outline', size: 'sm' })}
            >
              {t.openRules}
            </Link>
          )
        }
      >
        {failure && (
          <div className={PANEL_ALERT}>
            <ListAlert
              title={data ? t.stale : t.failed}
              message={artifactErrorText(failure)}
              {...access.retry}
              results={panel}
            />
          </div>
        )}
        {access.loading && <PanelLoading />}
        {data && <Rules kind={kind} access={data} known={known} />}
      </Panel>
      {kind === 'skill' && data && (
        <GivenOut artifact={view} access={data} known={known} heir={page} />
      )}
    </div>
  );
}

/** `/skills/:slug/access` and `/subagents/:slug/access` (admins only); `?user=<id>` checks a person. */
export function AccessPage({ kind }: { kind: ArtifactKind }) {
  const { slug = '' } = useParams();
  return (
    // Another artifact is another page: an open question must not stay.
    <ArtifactGate key={`${kind}/${slug}`} kind={kind} slug={slug}>
      {(view, { known }) => (
        <ArtifactFrame view={view} known={known} shown={view.current} old={false} tab="access">
          <Access view={view} />
        </ArtifactFrame>
      )}
    </ArtifactGate>
  );
}
