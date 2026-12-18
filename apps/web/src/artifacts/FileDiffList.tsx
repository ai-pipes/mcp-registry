import type { FileDiff } from '@mcp/contracts';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { parsePatch, type PatchLine } from './parsePatch.ts';

type ChangedFile = FileDiff & { status: Exclude<FileDiff['status'], 'unchanged'> };

const isChanged = (d: FileDiff): d is ChangedFile => d.status !== 'unchanged';

const MARK: Record<PatchLine['kind'], string> = { add: '+', del: '-', ctx: ' ' };
const ROW: Record<PatchLine['kind'], string> = {
  add: 'diff-line-add',
  del: 'diff-line-del',
  ctx: '',
};

/** Lines are plain text nodes: artifact content is untrusted. */
function Patch({ patch }: { patch: string }) {
  const { hunks } = parsePatch(patch);
  return (
    <div className="overflow-x-auto font-mono text-xs">
      {hunks.map((hunk, i) => (
        <div key={i}>
          <div className="bg-muted px-2 py-1 text-muted-foreground">{hunk.header}</div>
          {hunk.lines.map((l, j) => (
            <div key={j} data-diff-line={l.kind} className={cn('flex whitespace-pre', ROW[l.kind])}>
              <span className="w-10 shrink-0 px-1 text-right text-muted-foreground select-none">
                {l.oldNo}
              </span>
              <span className="w-10 shrink-0 px-1 text-right text-muted-foreground select-none">
                {l.newNo}
              </span>
              <span className="w-4 shrink-0 text-center select-none">{MARK[l.kind]}</span>
              <span>
                <VisibleText text={l.text} />
              </span>
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}

function FileBody({ diff }: { diff: FileDiff }) {
  if (diff.tooLarge) {
    return <p className="p-3 text-sm text-muted-foreground">{strings.diff.tooLarge}</p>;
  }
  if (diff.patch === null) {
    return <p className="p-3 text-sm text-muted-foreground">{strings.diff.binaryChanged}</p>;
  }
  return <Patch patch={diff.patch} />;
}

/** One card per changed file (path, status, patch); unchanged files collapse into one line. */
export function FileDiffList({ diffs }: { diffs: FileDiff[] }) {
  const changed = diffs.filter(isChanged);
  const unchanged = diffs.length - changed.length;
  if (changed.length === 0) {
    return <p className="text-sm text-muted-foreground">{strings.diff.noChanges}</p>;
  }
  return (
    <div className="flex flex-col gap-4">
      {changed.map((d) => (
        <section key={d.path} aria-label={d.path} className="overflow-hidden rounded-lg border">
          <header className="flex items-center justify-between gap-2 border-b px-3 py-2">
            <h2 className="truncate font-mono text-sm font-medium">
              <VisibleText text={d.path} />
            </h2>
            <Badge variant={d.status === 'removed' ? 'destructive' : 'secondary'}>
              {strings.diff.status[d.status]}
            </Badge>
          </header>
          <FileBody diff={d} />
        </section>
      ))}
      {unchanged > 0 && (
        <p className="text-sm text-muted-foreground">{strings.diff.unchangedFiles(unchanged)}</p>
      )}
    </div>
  );
}
