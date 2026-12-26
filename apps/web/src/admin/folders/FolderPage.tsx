import { Link, useNavigate, useParams } from 'react-router';
import { useFolders } from '@/api/artifacts.ts';
import { closesPage } from '@/api/queryClient.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';
import { FolderDetailsForm } from './FolderDetailsForm.tsx';
import { PolicyEditor } from './PolicyEditor.tsx';

const t = strings.folders;

function BackLink() {
  return (
    <Link to="/folders" className="text-sm text-muted-foreground hover:underline">
      {t.back}
    </Link>
  );
}

function ExistingFolder({ slug }: { slug: string }) {
  const folders = useFolders('all');
  if (closesPage(folders)) return <ErrorAlert message={artifactErrorText(folders.error)} />;
  if (folders.data === undefined) return <Skeleton className="h-48 w-full" />;
  const folder = folders.data.find((f) => f.slug === slug);
  if (!folder) return <EmptyState title={t.notFound} />;
  return (
    <>
      <h1 className="text-2xl font-semibold">{folder.name}</h1>
      <FolderDetailsForm key={folder.slug} folder={folder} onSaved={() => undefined} />
      <PolicyEditor key={folder.slug} folder={folder} />
    </>
  );
}

/** `/admin/folders/new` (create) and `/admin/folders/:slug` (details and policy). */
export function FolderPage() {
  const { slug } = useParams();
  const navigate = useNavigate();
  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-4">
      <BackLink />
      {slug === undefined ? (
        <>
          <h1 className="text-2xl font-semibold">{t.createTitle}</h1>
          <FolderDetailsForm
            onSaved={(created) =>
              void navigate(`/admin/folders/${encodeURIComponent(created.slug)}`)
            }
          />
        </>
      ) : (
        <ExistingFolder slug={slug} />
      )}
    </div>
  );
}
