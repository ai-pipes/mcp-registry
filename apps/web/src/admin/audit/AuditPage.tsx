import { AuditList, type AuditEntry, type UserSummary } from '@mcp/contracts';
import { useInfiniteQuery } from '@tanstack/react-query';
import { type FormEvent, useId, useState } from 'react';
import { useSearchParams } from 'react-router';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { useUsers } from '@/api/queries.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { formatDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';

const t = strings.audit;
const PAGE = 100;
const ANYONE = '__anyone__';

/** The filters of `GET /api/audit`, kept in the page's query string under the same names. */
const FILTERS = ['actor', 'action', 'from', 'to'] as const;
type FilterName = (typeof FILTERS)[number];
type Filters = Record<FilterName, string>;

function filtersOf(params: URLSearchParams): Filters {
  return {
    actor: params.get('actor') ?? '',
    action: params.get('action') ?? '',
    from: params.get('from') ?? '',
    to: params.get('to') ?? '',
  };
}

const pad = (n: number) => String(n).padStart(2, '0');

/** An ISO instant as the local wall-clock value of a `datetime-local` input; '' when unreadable. */
function toLocalInput(iso: string): string {
  const d = new Date(iso);
  if (iso === '' || Number.isNaN(d.getTime())) return '';
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/**
 * A `datetime-local` value (local time, to the minute) as an ISO UTC instant; '' when empty. The
 * end of a range takes the whole minute it names, since the server's `to` is inclusive.
 */
function fromLocalInput(value: string, endOfMinute: boolean): string {
  if (value === '') return '';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return '';
  if (endOfMinute) d.setSeconds(59, 999);
  return d.toISOString();
}

/** The field a 422 of `GET /api/audit` names (`<field>: <reason>`), or null for any other error. */
function fieldOf(error: unknown): FilterName | null {
  if (!isApiError(error) || error.status !== 422) return null;
  return FILTERS.find((name) => error.message.startsWith(`${name}:`)) ?? null;
}

/**
 * The filter bar. Its drafts start from the address (the page remounts it whenever the address
 * changes); the person applies at once, the action and the dates with "Apply".
 */
function AuditFilters({
  applied,
  people,
  errorField,
  errorText,
  onApply,
}: {
  applied: Filters;
  people: UserSummary[];
  errorField: FilterName | null;
  errorText: string;
  onApply: (next: Filters) => void;
}) {
  const id = useId();
  const [action, setAction] = useState(applied.action);
  const [from, setFrom] = useState(toLocalInput(applied.from));
  const [to, setTo] = useState(toLocalInput(applied.to));
  const draft = (actor: string): Filters => ({
    actor,
    action: action.trim(),
    // An untouched date keeps the exact instant of the address; an empty field (also one whose
    // address value was unreadable) drops it.
    from:
      from !== '' && from === toLocalInput(applied.from)
        ? applied.from
        : fromLocalInput(from, false),
    to: to !== '' && to === toLocalInput(applied.to) ? applied.to : fromLocalInput(to, true),
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onApply(draft(applied.actor));
  };
  const errorId = (name: FilterName) => `${id}-${name}-error`;
  const invalid = (name: FilterName) =>
    errorField === name ? { 'aria-invalid': true as const, 'aria-describedby': errorId(name) } : {};
  const fieldError = (name: FilterName) =>
    errorField === name && (
      <p id={errorId(name)} className="text-sm text-destructive">
        {errorText}
      </p>
    );
  const items = [
    { value: ANYONE, label: t.anyone },
    ...people.map((p) => ({ value: p.id, label: p.name })),
  ];

  return (
    <form className="flex flex-wrap items-start gap-4" noValidate onSubmit={submit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-actor`}>{t.filterActor}</Label>
        <Select
          value={applied.actor === '' ? ANYONE : applied.actor}
          onValueChange={(v) => onApply(draft(v === ANYONE || v === null ? '' : v))}
          items={items}
        >
          <SelectTrigger id={`${id}-actor`} size="sm" className="min-w-40" {...invalid('actor')}>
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
        {fieldError('actor')}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-action`}>{t.filterAction}</Label>
        <Input
          id={`${id}-action`}
          size="sm"
          className="w-48"
          value={action}
          placeholder={t.actionPlaceholder}
          onChange={(e) => setAction(e.target.value)}
          {...invalid('action')}
        />
        {fieldError('action')}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-from`}>{t.filterFrom}</Label>
        <Input
          id={`${id}-from`}
          type="datetime-local"
          size="sm"
          className="w-auto"
          value={from}
          onChange={(e) => setFrom(e.target.value)}
          {...invalid('from')}
        />
        {fieldError('from')}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-to`}>{t.filterTo}</Label>
        <Input
          id={`${id}-to`}
          type="datetime-local"
          size="sm"
          className="w-auto"
          value={to}
          onChange={(e) => setTo(e.target.value)}
          {...invalid('to')}
        />
        {fieldError('to')}
      </div>
      <div className="flex gap-2 self-end">
        <Button type="submit" size="sm">
          {t.apply}
        </Button>
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() => onApply({ actor: '', action: '', from: '', to: '' })}
        >
          {t.clear}
        </Button>
      </div>
    </form>
  );
}

/** One record; the row's tooltip names the request id it was written under, when there is one. */
function AuditRow({ e, names }: { e: AuditEntry; names: Map<string, string> }) {
  const cells = (
    <>
      <TableCell>
        <time dateTime={e.at}>{formatDateTime(e.at)}</time>
      </TableCell>
      <TableCell>{e.actorId === null ? t.system : (names.get(e.actorId) ?? e.actorId)}</TableCell>
      <TableCell className="font-mono text-xs">{e.action}</TableCell>
      <TableCell className="font-mono text-xs">{e.target ?? strings.common.empty}</TableCell>
      <TableCell className="whitespace-normal font-mono text-xs">
        {Object.keys(e.meta).length === 0 ? strings.common.empty : JSON.stringify(e.meta)}
      </TableCell>
      <TableCell className="font-mono text-xs">{e.ip ?? strings.common.empty}</TableCell>
      <TableCell>{e.via === null ? strings.common.empty : t.via[e.via]}</TableCell>
    </>
  );
  if (e.requestId === null) return <TableRow>{cells}</TableRow>;
  return (
    <Tooltip>
      <TooltipTrigger render={<TableRow tabIndex={0} />}>{cells}</TooltipTrigger>
      <TooltipContent className="font-mono">{t.requestId(e.requestId)}</TooltipContent>
    </Tooltip>
  );
}

/** `/admin/audit`: administrator actions, newest first, filtered through the query string. */
export function AuditPage() {
  const [params, setParams] = useSearchParams();
  const applied = filtersOf(params);
  const key = FILTERS.map((name) => applied[name]).join('\n');
  const users = useUsers();
  const audit = useInfiniteQuery({
    queryKey: ['audit', applied],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams({ limit: String(PAGE) });
      for (const name of FILTERS) if (applied[name] !== '') q.set(name, applied[name]);
      if (pageParam) q.set('before', pageParam);
      return api.get(`/api/audit?${q.toString()}`, AuditList);
    },
    getNextPageParam: (last) => (last.length < PAGE ? undefined : last[last.length - 1]?.id),
  });
  const names = new Map((users.data ?? []).map((u) => [u.id, u.name]));
  const rows = audit.data?.pages.flat() ?? [];
  const errorField = audit.isError ? fieldOf(audit.error) : null;

  const apply = (next: Filters) => {
    const q = new URLSearchParams();
    for (const name of FILTERS) if (next[name] !== '') q.set(name, next[name]);
    setParams(q);
  };

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-4">
      <h1 className="text-2xl font-semibold">{t.title}</h1>
      <p className="text-sm text-muted-foreground">{t.hint}</p>
      <AuditFilters
        key={key}
        applied={applied}
        people={users.data ?? []}
        errorField={errorField}
        errorText={audit.error?.message ?? ''}
        onApply={apply}
      />
      {errorField !== null ? null : audit.isError ? (
        <ErrorAlert error={audit.error} />
      ) : audit.data === undefined ? (
        <Skeleton className="h-32 w-full" />
      ) : rows.length === 0 ? (
        <p className="text-muted-foreground">{t.empty}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t.columns.at}</TableHead>
              <TableHead>{t.columns.actor}</TableHead>
              <TableHead>{t.columns.action}</TableHead>
              <TableHead>{t.columns.target}</TableHead>
              <TableHead>{t.columns.meta}</TableHead>
              <TableHead>{t.columns.ip}</TableHead>
              <TableHead>{t.columns.via}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((e) => (
              <AuditRow key={e.id} e={e} names={names} />
            ))}
          </TableBody>
        </Table>
      )}
      {audit.hasNextPage && (
        <div>
          <Button
            variant="outline"
            disabled={audit.isFetchingNextPage}
            onClick={() => void audit.fetchNextPage()}
          >
            {t.loadMore}
          </Button>
        </div>
      )}
    </div>
  );
}
