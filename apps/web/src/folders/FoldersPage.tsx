import { type FolderView } from '@mcp/contracts';
import { FolderIcon, PlusIcon } from 'lucide-react';
import { Link, useSearchParams } from 'react-router';
import { useSetFolderArchived } from '@/api/artifactMutations.ts';
import { useFolders } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { FolderSubscribeButton } from '@/skillset/FolderSubscribeButton.tsx';
import { notify } from '@/lib/notify.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.folders;

/** The folder every artifact can fall back to; the server refuses to archive it. */
const GENERAL = 'general';

type FolderStatus = 'active' | 'archived';

function ArchiveButton({ folder }: { folder: FolderView }) {
  const mutation = useSetFolderArchived(folder.slug);
  const archived = folder.status === 'archived';
  const label = archived ? t.unarchive : t.archive;
  return (
    <ConfirmDialog
      trigger={<Button variant="outline">{label}</Button>}
      title={archived ? t.unarchiveTitle(folder.name) : t.archiveTitle(folder.name)}
      description={
        archived
          ? undefined
          : t.archiveDescription(folder.counts.skill.active, folder.counts.subagent.active)
      }
      confirmLabel={label}
      destructive={!archived}
      errorText={artifactErrorText}
      onConfirm={async () => {
        await mutation.mutateAsync(!archived);
        notify.success(archived ? t.unarchived : t.archived);
      }}
    />
  );
}

function FolderRow({ folder, isAdmin }: { folder: FolderView; isAdmin: boolean }) {
  const slug = encodeURIComponent(folder.slug);
  return (
    <TableRow>
      <TableCell>
        <Link
          to={`/skills?folder=${slug}`}
          className="font-medium underline-offset-4 hover:underline"
        >
          {folder.name}
        </Link>
        <div className="font-mono text-xs text-muted-foreground">{folder.slug}</div>
      </TableCell>
      <TableCell className="max-w-md whitespace-normal">{folder.description}</TableCell>
      <TableCell>
        <div className="flex flex-wrap items-center gap-2">
          <span>{t.skills(folder.counts.skill.active)}</span>
          <span>{t.subagents(folder.counts.subagent.active)}</span>
          {folder.audience !== undefined && (
            <Badge variant="outline">{t.audience[folder.audience]}</Badge>
          )}
          {folder.review === 'required' && <Badge variant="outline">{t.reviewRequired}</Badge>}
          {folder.canPublish && <Badge variant="secondary">{t.canPublish}</Badge>}
        </div>
      </TableCell>
      <TableCell>
        <div className="flex flex-wrap justify-end gap-2">
          {folder.status === 'active' && <FolderSubscribeButton folder={folder.slug} />}
          {isAdmin && (
            <>
              <Link
                to={`/admin/folders/${slug}`}
                className={cn(buttonVariants({ variant: 'outline' }))}
              >
                {t.edit}
              </Link>
              {(folder.status === 'archived' || folder.slug !== GENERAL) && (
                <ArchiveButton folder={folder} />
              )}
            </>
          )}
        </div>
      </TableCell>
    </TableRow>
  );
}

/** `/folders`: the folders the caller can see; admins also create, edit and archive them. */
export function FoldersPage() {
  const [params, setParams] = useSearchParams();
  const status: FolderStatus = params.get('status') === 'archived' ? 'archived' : 'active';
  const { me } = useAuth();
  const isAdmin = me?.role === 'admin';
  const folders = useFolders(status);

  let body;
  if (folders.isError) body = <ErrorAlert message={artifactErrorText(folders.error)} />;
  else if (folders.data === undefined) body = <Skeleton className="h-32 w-full" />;
  else if (folders.data.length === 0) {
    body = (
      <EmptyState icon={FolderIcon} title={status === 'archived' ? t.emptyArchived : t.empty} />
    );
  } else {
    body = (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.name}</TableHead>
            <TableHead>{t.columns.description}</TableHead>
            <TableHead>{t.columns.contents}</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          {folders.data.map((f) => (
            <FolderRow key={f.slug} folder={f} isAdmin={isAdmin} />
          ))}
        </TableBody>
      </Table>
    );
  }

  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">{t.title}</h1>
        {isAdmin && (
          <Link to="/admin/folders/new" className={cn(buttonVariants())}>
            <PlusIcon aria-hidden className="size-4" />
            {t.new}
          </Link>
        )}
      </div>
      <Tabs
        value={status}
        onValueChange={(v) =>
          setParams(v === 'archived' ? { status: 'archived' } : {}, { replace: true })
        }
      >
        <TabsList aria-label={t.status}>
          <TabsTrigger value="active">{t.statusActive}</TabsTrigger>
          <TabsTrigger value="archived">{t.statusArchived}</TabsTrigger>
        </TabsList>
      </Tabs>
      {body}
    </div>
  );
}
