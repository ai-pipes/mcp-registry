import type { AccessInput, AdminTool, ServerView } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { TriangleAlertIcon } from 'lucide-react';
import { useState } from 'react';
import { api } from '@/api/client.ts';
import { queryKeys } from '@/api/queries.ts';
import { Finding } from '@/artifacts/ChecksPanel.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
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
import { ToolAccessDialog } from './ToolAccessDialog.tsx';
import {
  BATCH_LIMIT,
  TOOL_FILTERS,
  findTools,
  isToolFilter,
  type ToolFilter,
} from './toolRules.ts';

const t = strings.tools;

type Change =
  | { route: 'hidden'; body: { hidden: boolean } }
  | { route: 'access'; body: { access: AccessInput | null } };

const namesOf = (list: AdminTool[]) => list.map((tool) => tool.name);

/** One change of several tools: one request, or one per 500 tools. */
function useChangeTools(slug: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ names, route, body }: { names: string[] } & Change) => {
      const batches = Array.from({ length: Math.ceil(names.length / BATCH_LIMIT) }, (_, i) =>
        names.slice(i * BATCH_LIMIT, (i + 1) * BATCH_LIMIT),
      );
      const url = `/api/servers/${encodeURIComponent(slug)}/tools/${route}`;
      await Promise.all(batches.map((batch) => api.put(url, { tools: batch, ...body })));
    },
    onSuccess: (_, { route }) => notify.success(route === 'hidden' ? t.hiddenSaved : t.accessSaved),
    onSettled: () => client.invalidateQueries({ queryKey: queryKeys.tools(slug) }),
  });
}

function HintBadges({ annotations }: { annotations: AdminTool['annotations'] }) {
  return (
    <>
      {annotations.readOnlyHint === true && <Badge variant="secondary">{t.claimsReadOnly}</Badge>}
      {annotations.destructiveHint === true && (
        <Badge variant="destructive">{t.claimsDestructive}</Badge>
      )}
    </>
  );
}

function RuleSummary({ access }: { access: AdminTool['access'] }) {
  if (access?.kind !== 'groups') {
    return <span className="text-muted-foreground">{t.accessInherit}</span>;
  }
  const people = access.users?.length ?? 0;
  return <>{[...access.groups, ...(people > 0 ? [t.people(people)] : [])].join(', ')}</>;
}

/**
 * Tools of a server as the admin sees them (hidden ones included): search and filters, and hiding or
 * restricting the tools picked. Only tools the list shows can be picked, so nothing unseen changes.
 */
export function ToolsTable({
  slug,
  tools,
  server,
}: {
  slug: string;
  tools: AdminTool[];
  server: Pick<ServerView, 'access' | 'newTools'>;
}) {
  const change = useChangeTools(slug);
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<ToolFilter>('all');
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const [editing, setEditing] = useState<AdminTool[] | null>(null);

  const found = findTools(tools, filter, query);
  const selected = found.filter((tool) => picked.has(tool.name));
  const flagged = tools.filter((tool) => tool.checks).length;
  const pick = (list: string[], on: boolean) => {
    const next = new Set(selected.map((tool) => tool.name));
    for (const name of list) {
      if (on) next.add(name);
      else next.delete(name);
    }
    setPicked(next);
  };
  const hide = (list: string[], hidden: boolean) =>
    change.mutate({ names: list, route: 'hidden', body: { hidden } });

  return (
    <div className="flex flex-col gap-3">
      {flagged > 0 && (
        <p
          role="status"
          className="flex items-center gap-2 rounded-md border bg-muted/50 p-3 text-sm"
        >
          <TriangleAlertIcon aria-hidden className="size-4 shrink-0" />
          {t.flagged(flagged)}
        </p>
      )}
      {server.newTools !== 'hide' && tools.some((tool) => tool.access !== undefined) && (
        <p role="status" className="text-sm text-muted-foreground">
          {t.newToolsAdvice}
        </p>
      )}
      {change.isError && editing === null && <ErrorAlert error={change.error} />}
      <div className="flex flex-wrap items-center gap-2">
        <Input
          type="search"
          aria-label={t.search}
          placeholder={t.search}
          className="max-w-xs"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <Select
          value={filter}
          onValueChange={(v) => isToolFilter(v) && setFilter(v)}
          items={TOOL_FILTERS.map((f) => ({ value: f, label: t.filters[f] }))}
        >
          <SelectTrigger aria-label={t.filter} className="min-w-44">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {TOOL_FILTERS.map((f) => (
              <SelectItem key={f} value={f}>
                {t.filters[f]}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <span role="status" className="text-sm text-muted-foreground">
            {t.selected(selected.length)}
          </span>
          <Button
            variant="outline"
            size="sm"
            disabled={selected.length === 0 || change.isPending}
            onClick={() => {
              change.reset();
              setEditing(selected);
            }}
          >
            {t.editAccess}
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={selected.length === 0 || change.isPending}
            onClick={() => hide(namesOf(selected), true)}
          >
            {t.hide}
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={selected.length === 0 || change.isPending}
            onClick={() => hide(namesOf(selected), false)}
          >
            {t.show}
          </Button>
        </div>
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>
              <Checkbox
                aria-label={t.selectAll}
                checked={found.length > 0 && selected.length === found.length}
                disabled={found.length === 0}
                onCheckedChange={(on) => pick(namesOf(found), on)}
              />
            </TableHead>
            <TableHead>{t.columns.name}</TableHead>
            <TableHead>{t.columns.description}</TableHead>
            <TableHead>{t.columns.access}</TableHead>
            <TableHead>{t.columns.hidden}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {found.length === 0 && (
            <TableRow>
              <TableCell colSpan={5} className="text-sm text-muted-foreground">
                {t.nothingFound}
              </TableCell>
            </TableRow>
          )}
          {found.map((tool) => (
            <TableRow key={tool.name} className={tool.hidden ? 'opacity-60' : undefined}>
              <TableCell>
                <Checkbox
                  aria-label={t.selectAria(tool.name)}
                  checked={picked.has(tool.name)}
                  onCheckedChange={(on) => pick([tool.name], on)}
                />
              </TableCell>
              <TableCell className="font-mono text-xs">
                <VisibleText text={tool.name} />
              </TableCell>
              {/* A finding breaks anywhere, so on a phone the column would shrink to pieces of words. */}
              <TableCell className="min-w-72 whitespace-normal text-sm text-muted-foreground">
                <div className="flex flex-wrap items-center gap-1.5">
                  <HintBadges annotations={tool.annotations} />
                </div>
                <VisibleText text={tool.description} />
                {tool.checks && (
                  <ul className="mt-2 flex flex-col gap-1.5 text-foreground">
                    {tool.checks.findings.map((f, i) => (
                      <Finding key={i} finding={f} />
                    ))}
                  </ul>
                )}
              </TableCell>
              <TableCell className="text-sm whitespace-normal">
                <RuleSummary access={tool.access} />
              </TableCell>
              <TableCell>
                <Checkbox
                  aria-label={t.hiddenAria(tool.name)}
                  checked={tool.hidden}
                  disabled={change.isPending}
                  onCheckedChange={(checked) => hide([tool.name], checked)}
                />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {editing !== null && (
        <ToolAccessDialog
          tools={editing}
          serverAccess={server.access}
          onSave={(access) =>
            change.mutateAsync({ names: namesOf(editing), route: 'access', body: { access } })
          }
          onClose={() => setEditing(null)}
        />
      )}
    </div>
  );
}
