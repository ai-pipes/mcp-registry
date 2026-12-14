import type { ArtifactKind } from '@mcp/contracts';
import { Link, useParams, useSearchParams } from 'react-router';
import { useDiff } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { FileDiffList } from './FileDiffList.tsx';
import { artifactUrl, kindText } from './kinds.ts';

const t = strings.history;
const MAX_VERSION = 2_147_483_647;

const asNumber = (raw: string | null): number | undefined =>
  raw !== null && /^(0|[1-9]\d*)$/.test(raw) && Number(raw) <= MAX_VERSION
    ? Number(raw)
    : undefined;

/** `from` an integer >= 0, `to` an integer > from or `pending`; anything else is no range. */
function parseRange(params: URLSearchParams): { from: number; to: number | 'pending' } | null {
  const from = asNumber(params.get('from'));
  if (from === undefined) return null;
  const rawTo = params.get('to');
  if (rawTo === 'pending') return { from, to: 'pending' };
  const to = asNumber(rawTo);
  return to !== undefined && to > from ? { from, to } : null;
}

interface Props {
  kind: ArtifactKind;
  slug: string;
  from: number;
  to: number | 'pending';
}

function Diff({ kind, slug, from, to }: Props) {
  const diff = useDiff(kind, slug, from, to);
  if (diff.isError) {
    return isApiError(diff.error) && diff.error.status === 404 ? (
      <EmptyState title={kindText(kind).notFound} />
    ) : (
      <ErrorAlert message={artifactErrorText(diff.error)} />
    );
  }
  if (diff.data === undefined) return <Skeleton className="h-40 w-full" />;
  return <FileDiffList diffs={diff.data} />;
}

/** `/skills/:slug/diff?from=&to=` (and subagents); `to` may be `pending`. */
export function DiffPage({ kind }: { kind: ArtifactKind }) {
  const { slug = '' } = useParams();
  const [params] = useSearchParams();
  const range = parseRange(params);
  const link = 'text-primary underline underline-offset-4';
  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">
          {range === null
            ? t.badRange
            : range.to === 'pending'
              ? t.pendingTitle
              : t.diffTitle(range.from, range.to)}
        </h1>
        <nav className="flex gap-4 text-sm">
          <Link to={artifactUrl(kind, slug, 'history')} className={link}>
            {t.backToHistory}
          </Link>
          <Link to={artifactUrl(kind, slug)} className={link}>
            {t.backToArtifact}
          </Link>
        </nav>
      </header>
      {range !== null && <Diff kind={kind} slug={slug} from={range.from} to={range.to} />}
    </div>
  );
}
