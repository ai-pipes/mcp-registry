import type { FolderView } from '@mcp/contracts';
import { useRef, useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { useCreateFolder } from '@/api/artifactMutations.ts';
import { useFolders } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { BackLink } from '@/components/BackLink.tsx';
import { Bar } from '@/components/Bar.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { ArchiveFolderDialog } from '@/folders/ArchiveFolderDialog.tsx';
import { canSetArchived } from '@/folders/folderList.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { EditFolderDialog } from './EditFolderDialog.tsx';
import { FolderAside } from './FolderAside.tsx';
import { FolderDetailsForm } from './FolderDetailsForm.tsx';
import { RulesPanel } from './RulesPanel.tsx';
import { RulesSheet } from './RulesSheet.tsx';
import { useFolderUse } from './useFolderUse.ts';

const t = strings.folders;
const rules = strings.folderRules;

const PAGE = 'flex w-full flex-col gap-7 outline-none';
const LIST = '/folders';

function Folder({ folder, known }: { folder: FolderView; known: boolean }) {
  const { slug, name, description, status, ownPolicy } = folder;
  const page = useRef<HTMLDivElement>(null);
  const use = useFolderUse(folder);
  // The folder as it was when its archiving was asked about.
  const [asked, setAsked] = useState<FolderView>();
  const [asking, setAsking] = useState(false);
  // `n` counts the openings: each begins anew.
  const [sheet, setSheet] = useState({ n: 0, open: false });
  const change = () => setSheet(({ n }) => ({ n: n + 1, open: true }));
  const archived = status === 'archived';
  return (
    <div ref={page} tabIndex={-1} className={PAGE}>
      <PageHeader
        title={
          <>
            <VisibleText text={name} />
            {archived && (
              <>
                {' '}
                <Badge variant="secondary" className="align-middle font-normal tracking-normal">
                  {strings.artifacts.archivedBadge}
                </Badge>
              </>
            )}
          </>
        }
        description={
          <>
            <VisibleText text={description} />
            <code className="block font-mono text-sm wrap-anywhere">
              <VisibleText text={slug} />
            </code>
          </>
        }
        actions={
          <>
            <EditFolderDialog folder={folder} />
            {canSetArchived(folder) && (
              <Button
                variant={archived ? 'default' : 'ghost'}
                className={cn(!archived && 'text-destructive hover:text-destructive')}
                onClick={() => {
                  setAsked(folder);
                  setAsking(true);
                }}
              >
                {archived ? t.restore : t.archive}
              </Button>
            )}
          </>
        }
      />
      {archived && <Bar>{t.isArchived}</Bar>}
      {ownPolicy === false && known && (
        <Bar
          title={rules.none}
          actions={
            <HandOverButton heir={page} onClick={change}>
              {rules.set}
            </HandOverButton>
          }
        >
          {archived ? rules.noneHintArchived : rules.noneHint}
        </Bar>
      )}
      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_19.5rem]">
        <RulesPanel
          folder={folder}
          known={known}
          waiting={use.waiting.known}
          onChange={change}
          heir={page}
        />
        <FolderAside folder={folder} known={known} use={use} heir={page} />
      </div>
      <RulesSheet
        key={sheet.n}
        folder={folder}
        known={known}
        open={sheet.open}
        onClose={() => setSheet((s) => ({ ...s, open: false }))}
        heir={page}
        given={use.given.known}
        waiting={use.waiting.known}
      />
      {asked && (
        <ArchiveFolderDialog
          key={asked.status}
          folder={asked}
          open={asking}
          onOpenChange={setAsking}
          heir={page}
        />
      )}
    </div>
  );
}

/** The folder of the address, or why there is none to show. */
function ExistingFolder({ slug }: { slug: string }) {
  const { data, known, failure, retry } = useLoaded(useFolders('all'));
  const page = useRef<HTMLDivElement>(null);
  const folder = data?.find((f) => f.slug === slug);
  let body: ReactNode = null;
  if (folder) body = <Folder folder={folder} known={known !== undefined} />;
  else if (known) {
    body = (
      <EmptyState
        title={t.notFound}
        description={t.notFoundHint}
        action={
          <Link to={LIST} className={buttonVariants({ variant: 'outline' })}>
            {t.all}
          </Link>
        }
      />
    );
  } else if (!failure) {
    body = (
      <div role="status">
        <span className="sr-only">{strings.common.loading}</span>
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  }
  return (
    <div ref={page} tabIndex={-1} className={PAGE}>
      <BackLink to={LIST}>{t.title}</BackLink>
      {failure && (
        <ListAlert
          title={folder ? t.stale : t.failed}
          message={artifactErrorText(failure)}
          {...retry}
          results={page}
        />
      )}
      {body}
    </div>
  );
}

function NewFolder() {
  const { mutateAsync } = useCreateFolder();
  const navigate = useNavigate();
  return (
    <div className="mx-auto flex w-full max-w-[51.25rem] flex-col gap-7">
      <BackLink to={LIST}>{t.title}</BackLink>
      <PageHeader title={t.createTitle} description={t.createDescription} />
      <div className={cn(CARD, 'px-4 py-5 md:px-6')}>
        <FolderDetailsForm
          save={mutateAsync}
          onSaved={({ slug }) => void navigate(`/admin/folders/${encodeURIComponent(slug)}`)}
          cancel={
            <Link to={LIST} className={buttonVariants({ variant: 'outline' })}>
              {strings.confirm.cancel}
            </Link>
          }
        />
      </div>
    </div>
  );
}

/** `/admin/folders/new` (create) and `/admin/folders/:slug` (what it is, its rules, how it is used). */
export function FolderPage() {
  const { slug } = useParams();
  // Another folder is another page: an open question must not stay.
  return slug === undefined ? <NewFolder /> : <ExistingFolder key={slug} slug={slug} />;
}
