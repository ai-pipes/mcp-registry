import { type ArtifactKind, type ArtifactSummary } from '@mcp/contracts';
import { SearchIcon, SparklesIcon } from 'lucide-react';
import { type SubmitEventHandler } from 'react';
import { Link, useSearchParams } from 'react-router';
import { useArtifactPages, useFolders, type ListStatus } from '@/api/artifacts.ts';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { formatDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';
import { artifactUrl, kindText } from './kinds.ts';
import { usePublishableFolders } from './rights.ts';

const t = strings.artifacts;
const ALL = 'all';

const STATUSES: ListStatus[] = ['active', 'archived', 'all'];
const STATUS_LABEL: Record<ListStatus, string> = {
  active: t.statusActive,
  archived: t.statusArchived,
  all: t.statusAll,
};

/**
 * A filter dropdown. Base UI Select, not a native `<select>` (a native one breaks the strict CSP in
 * WebKit, see e2e/csp.spec.ts).
 */
function FilterSelect({
  id,
  value,
  onChange,
  items,
  disabled,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  items: { value: string; label: string }[];
  disabled?: boolean;
}) {
  return (
    <Select
      value={value}
      onValueChange={(v) => onChange(String(v))}
      items={items}
      disabled={disabled}
    >
      <SelectTrigger id={id} size="sm" className="min-w-40">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {items.map((i) => (
          <SelectItem key={i.value} value={i.value}>
            {i.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function ArtifactRow({ item, kind }: { item: ArtifactSummary; kind: ArtifactKind }) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          <Link to={artifactUrl(kind, item.slug)} className="hover:underline">
            {item.name}
          </Link>
          {item.version === null ? (
            <Badge variant="outline">{t.pendingBadge}</Badge>
          ) : (
            <span className="text-xs font-normal text-muted-foreground">
              {t.version(item.version)}
            </span>
          )}
          {item.status === 'archived' && <Badge variant="secondary">{t.archivedBadge}</Badge>}
        </CardTitle>
        <CardDescription>{item.description}</CardDescription>
        <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
          <span>{item.folder.name}</span>
          <time dateTime={item.updatedAt}>{formatDateTime(item.updatedAt)}</time>
        </p>
      </CardHeader>
    </Card>
  );
}

function asStatus(v: string | null): ListStatus {
  return STATUSES.find((s) => s === v) ?? 'active';
}

/**
 * `/skills` and `/subagents`: the list with search; `?q=&status=&folder=` drive the request. The
 * list comes a page at a time, "Show more" adds the next one; a search is one page.
 */
export function ArtifactListPage({ kind }: { kind: ArtifactKind }) {
  const [params, setParams] = useSearchParams();
  const q = (params.get('q') ?? '').trim();
  const status = asStatus(params.get('status'));
  const folder = params.get('folder') ?? '';
  const text = kindText(kind);
  const folders = useFolders('all');
  const publishable = usePublishableFolders();
  // Search finds active published artifacts only, so the status does not apply to it.
  const list = useArtifactPages(kind, q ? { q, folder } : { folder, status });
  const items = list.data?.pages.flatMap((page) => page.artifacts);

  const update = (key: string, value: string) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (value) next.set(key, value);
        else next.delete(key);
        return next;
      },
      { replace: true },
    );

  const onSubmit: SubmitEventHandler<HTMLFormElement> = (e) => {
    e.preventDefault();
    const value = new FormData(e.currentTarget).get('q');
    update('q', typeof value === 'string' ? value.trim() : '');
  };

  const folderItems = [
    { value: ALL, label: t.allFolders },
    ...(folders.data ?? []).map((f) => ({
      value: f.slug,
      label: f.status === 'archived' ? t.archivedFolder(f.name) : f.name,
    })),
  ];

  let body;
  if (items === undefined) {
    body = list.isError ? null : <Skeleton className="h-32 w-full" />;
  } else if (items.length === 0) {
    body = q ? (
      <EmptyState title={t.nothingFound} description={t.nothingFoundHint} />
    ) : (
      <EmptyState icon={SparklesIcon} title={text.empty} description={text.emptyHint} />
    );
  } else {
    body = (
      <ul className="flex flex-col gap-3">
        {items.map((item) => (
          <li key={item.slug}>
            <ArtifactRow item={item} kind={kind} />
          </li>
        ))}
      </ul>
    );
  }

  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">{text.title}</h1>
        {publishable.length > 0 && (
          <Button render={<Link to={artifactUrl(kind, undefined, 'new')} />}>{text.create}</Button>
        )}
      </div>
      <form onSubmit={onSubmit} role="search" className="flex gap-2">
        <Input
          key={q}
          type="search"
          name="q"
          aria-label={t.search}
          placeholder={t.searchPlaceholder}
          defaultValue={q}
          maxLength={500}
        />
        <Button type="submit" variant="secondary">
          <SearchIcon aria-hidden />
          {t.searchSubmit}
        </Button>
      </form>
      <div className="flex flex-wrap gap-4">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${kind}-status`}>{t.status}</Label>
          <FilterSelect
            id={`${kind}-status`}
            value={status}
            onChange={(v) => update('status', v === 'active' ? '' : v)}
            items={STATUSES.map((s) => ({ value: s, label: STATUS_LABEL[s] }))}
            disabled={q !== ''}
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${kind}-folder`}>{t.folder}</Label>
          <FilterSelect
            id={`${kind}-folder`}
            value={folder === '' ? ALL : folder}
            onChange={(v) => update('folder', v === ALL ? '' : v)}
            items={folderItems}
          />
        </div>
      </div>
      {q && items !== undefined && (
        <p className="text-sm text-muted-foreground" role="status">
          {t.found(items.length, kind)}
        </p>
      )}
      {body}
      {/* Below the artifacts already shown: a page that fails does not take them away. */}
      {list.isError && <ErrorAlert error={list.error} message={artifactErrorText(list.error)} />}
      {list.hasNextPage && (
        <div>
          <Button
            variant="outline"
            disabled={list.isFetchingNextPage}
            onClick={() => void list.fetchNextPage()}
          >
            {t.loadMore}
          </Button>
        </div>
      )}
    </div>
  );
}
