import type { ReviewItem } from '@mcp/contracts';
import { ClipboardCheckIcon } from 'lucide-react';
import { Link } from 'react-router';
import { useReviews } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { kindText } from '@/artifacts/kinds.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { formatDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';

const t = strings.reviews;

const reviewUrl = (kind: string, slug: string) => `/reviews/${kind}/${encodeURIComponent(slug)}`;

function ReviewRow({ item: { artifact, pending } }: { item: ReviewItem }) {
  return (
    <TableRow>
      <TableCell>{kindText(artifact.kind).one}</TableCell>
      <TableCell>
        <Link
          to={reviewUrl(artifact.kind, artifact.slug)}
          className="font-medium underline-offset-4 hover:underline"
        >
          {artifact.name || artifact.slug}
        </Link>
        <div className="font-mono text-xs text-muted-foreground">{artifact.slug}</div>
      </TableCell>
      <TableCell>{artifact.folder.name}</TableCell>
      <TableCell>{pending.authorName ?? t.unknownAuthor}</TableCell>
      <TableCell>
        <time dateTime={pending.createdAt}>{formatDateTime(pending.createdAt)}</time>
      </TableCell>
      <TableCell className="max-w-xs whitespace-normal">{pending.message}</TableCell>
      <TableCell>{pending.baseVersion === 0 ? t.new : t.update(pending.baseVersion)}</TableCell>
    </TableRow>
  );
}

/** `/reviews`: the versions waiting for the caller's review (the server filters the queue). */
export function ReviewsPage() {
  const reviews = useReviews();
  let body;
  if (reviews.isError) body = <ErrorAlert message={artifactErrorText(reviews.error)} />;
  else if (reviews.data === undefined) body = <Skeleton className="h-32 w-full" />;
  else if (reviews.data.length === 0) {
    body = <EmptyState icon={ClipboardCheckIcon} title={t.empty} description={t.emptyHint} />;
  } else {
    body = (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t.columns.kind}</TableHead>
            <TableHead>{t.columns.artifact}</TableHead>
            <TableHead>{t.columns.folder}</TableHead>
            <TableHead>{t.columns.author}</TableHead>
            <TableHead>{t.columns.submitted}</TableHead>
            <TableHead>{t.columns.message}</TableHead>
            <TableHead>{t.columns.change}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {reviews.data.map((item) => (
            <ReviewRow key={item.pending.id} item={item} />
          ))}
        </TableBody>
      </Table>
    );
  }
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-4">
      <h1 className="text-2xl font-semibold">{t.title}</h1>
      {body}
    </div>
  );
}
