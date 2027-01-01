import type { AdminTool } from '@mcp/contracts';
import { useRef, type RefObject } from 'react';
import { Finding } from '@/artifacts/ChecksPanel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { Checkbox } from '@/components/ui/checkbox';
import { Switch } from '@/components/ui/switch';
import { TableCell, TableRow } from '@/components/ui/table';
import { useHandOverFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { toolEffects, type ToolEffect } from './toolList.ts';

const t = strings.tools;

const BADGES = { reads: 'outline', changes: 'outline', deletes: 'destructive' } as const;

function Effect({ effect }: { effect: ToolEffect }) {
  return effect === 'unsaid' ? (
    <span className="text-muted-foreground">{t.effects.unsaid}</span>
  ) : (
    <Badge variant={BADGES[effect]}>{t.effects[effect]}</Badge>
  );
}

function Rule({ access }: { access: AdminTool['access'] }) {
  if (access?.kind !== 'groups') {
    return <span className="text-muted-foreground">{t.accessInherit}</span>;
  }
  const people = access.users?.length ?? 0;
  return (
    <VisibleText text={[...access.groups, ...(people > 0 ? [t.people(people)] : [])].join(', ')} />
  );
}

/** One tool of a server; in a narrow place a card with the tick at its left. */
export function ToolRow({
  tool,
  selected,
  onSelect,
  saving,
  onSeen,
  heir,
}: {
  tool: AdminTool;
  selected: boolean;
  onSelect: (on: boolean) => void;
  /** A change of tools is on its way. */
  saving: boolean;
  onSeen: (seen: boolean) => void;
  /** Takes the focus when the row goes: a filter may leave it out after the change. */
  heir: RefObject<HTMLElement | null>;
}) {
  const row = useRef<HTMLTableRowElement>(null);
  useHandOverFocus(row, heir);
  const name = visibleText(tool.name);
  const faded = cn(tool.hidden && 'opacity-60');
  return (
    // Important: the padding of a card is a rule of the table.
    <TableRow ref={row} className="relative @max-[860px]:pl-12!">
      <TableCell className="w-px @max-[860px]:absolute @max-[860px]:top-4 @max-[860px]:left-4.5">
        <Checkbox aria-label={t.selectAria(name)} checked={selected} onCheckedChange={onSelect} />
      </TableCell>
      <TableCell className={cn('whitespace-normal wrap-anywhere', faded)}>
        <code className="font-mono text-[0.8125rem] font-semibold">
          <VisibleText text={tool.name} />
        </code>
        <div className="text-[0.8125rem] text-muted-foreground">
          <VisibleText text={tool.description} />
        </div>
        {tool.checks && (
          <ul className="mt-2 flex flex-col gap-1.5">
            {tool.checks.findings.map((finding, i) => (
              <Finding key={i} finding={finding} />
            ))}
          </ul>
        )}
      </TableCell>
      <TableCell data-label={t.phone.effect} className={faded}>
        <span className="inline-flex flex-wrap items-center gap-1.5">
          {toolEffects(tool).map((effect) => (
            <Effect key={effect} effect={effect} />
          ))}
        </span>
      </TableCell>
      <TableCell
        data-label={t.phone.access}
        className={cn('whitespace-normal wrap-anywhere @min-[860px]:min-w-44', faded)}
      >
        <Rule access={tool.access} />
      </TableCell>
      <TableCell data-label={t.columns.seen}>
        <Switch
          aria-label={t.seenAria(name)}
          checked={!tool.hidden}
          disabled={saving}
          onCheckedChange={onSeen}
        />
      </TableCell>
    </TableRow>
  );
}
