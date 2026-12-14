import type { Baseline } from '@mcp/contracts';
import { LayersIcon } from 'lucide-react';
import { Link } from 'react-router';
import { useRemoveBaseline } from '@/api/artifactMutations.ts';
import { useBaselines, useFolders } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { BaselineDialog } from './BaselineDialog.tsx';

const t = strings.baselines;

function accessText(a: Baseline['access']): string {
  return a.kind === 'all' ? t.everyone : t.accessSummary(a.groups.length, a.users?.length ?? 0);
}

function BaselineRow({ baseline, folderName }: { baseline: Baseline; folderName: string }) {
  const remove = useRemoveBaseline();
  return (
    <TableRow>
      <TableCell>
        <Link
          to={`/skills/${encodeURIComponent(baseline.skill)}`}
          className="font-medium underline-offset-4 hover:underline"
        >
          {baseline.skill}
        </Link>
      </TableCell>
      <TableCell>{folderName}</TableCell>
      <TableCell>{accessText(baseline.access)}</TableCell>
      <TableCell>
        <Badge variant={baseline.mode === 'required' ? 'default' : 'secondary'}>
          {baseline.mode === 'required' ? t.modeRequired : t.modeDefault}
        </Badge>
      </TableCell>
      <TableCell>
        <div className="flex flex-wrap justify-end gap-2">
          <BaselineDialog baseline={baseline} />
          <ConfirmDialog
            trigger={<Button variant="outline">{t.remove}</Button>}
            title={t.removeTitle(baseline.skill)}
            description={t.removeDescription}
            confirmLabel={t.remove}
            destructive
            errorText={artifactErrorText}
            onConfirm={async () => {
              await remove.mutateAsync(baseline.skill);
              notify.success(t.removed);
            }}
          />
        </div>
      </TableCell>
    </TableRow>
  );
}

/** `/admin/baselines`: the skills given to everyone an access admits (admins only). */
export function BaselinesPage() {
  const baselines = useBaselines();
  // Folder names; a folder the list does not know (still loading, or failed) shows its slug.
  const folders = useFolders('all');
  const names = new Map((folders.data ?? []).map((f) => [f.slug, f.name]));

  let body;
  if (baselines.isError) body = <ErrorAlert message={artifactErrorText(baselines.error)} />;
  else if (baselines.data === undefined) body = <Skeleton className="h-32 w-full" />;
  else if (baselines.data.length === 0) body = <EmptyState icon={LayersIcon} title={t.empty} />;
  else {
    body = (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.skill}</TableHead>
            <TableHead>{t.columns.folder}</TableHead>
            <TableHead>{t.columns.access}</TableHead>
            <TableHead>{t.columns.mode}</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          {baselines.data.map((b) => (
            <BaselineRow key={b.skill} baseline={b} folderName={names.get(b.folder) ?? b.folder} />
          ))}
        </TableBody>
      </Table>
    );
  }

  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">{t.title}</h1>
        <BaselineDialog />
      </div>
      <p className="text-sm text-muted-foreground">{t.hint}</p>
      {body}
    </div>
  );
}
