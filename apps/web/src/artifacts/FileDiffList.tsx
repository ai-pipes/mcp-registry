import type { FileDiff } from '@mcp/contracts';
import { useId } from 'react';
import { CARD } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { countLines, parsePatch, type PatchLine } from './parsePatch.ts';

const t = strings.diff;

type ChangedFile = FileDiff & { status: Exclude<FileDiff['status'], 'unchanged'> };

const isChanged = (d: FileDiff): d is ChangedFile => d.status !== 'unchanged';

const MARK: Record<PatchLine['kind'], string> = { add: '+', del: '-', ctx: ' ' };
const ROW: Record<PatchLine['kind'], string> = {
  add: 'diff-line-add',
  del: 'diff-line-del',
  ctx: '',
};

const STATUS = { added: 'success', modified: 'outline', removed: 'destructive' } as const;

/** Lines are plain text nodes: artifact content is untrusted. */
function Patch({ patch }: { patch: string }) {
  const { hunks } = parsePatch(patch);
  return (
    <div className="py-px font-mono text-[0.8125rem]">
      {hunks.map((hunk, i) => (
        <div key={i}>
          <div className="bg-muted px-3 py-1 wrap-anywhere text-muted-foreground">
            {hunk.header}
          </div>
          {hunk.lines.map((l, j) => (
            <div
              key={j}
              data-diff-line={l.kind}
              className={cn('flex py-px whitespace-pre-wrap', ROW[l.kind])}
            >
              <span className="w-10 shrink-0 px-1 text-right text-muted-foreground select-none">
                {l.oldNo}
              </span>
              <span className="w-10 shrink-0 px-1 text-right text-muted-foreground select-none">
                {l.newNo}
              </span>
              <span className="w-6 shrink-0 text-center select-none">{MARK[l.kind]}</span>
              <span className="min-w-0 flex-1 pr-3 wrap-anywhere">
                <VisibleText text={l.text} />
              </span>
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}

/** In the place of the lines. */
function Note({ children }: { children: string }) {
  return <p className="px-4 py-5 text-muted-foreground md:px-6">{children}</p>;
}

/** A file that came or went without a line in it: its patch has nothing but the names. */
const isEmpty = ({ status, patch }: ChangedFile) =>
  status !== 'modified' && patch !== null && parsePatch(patch).hunks.length === 0;

function FileBody({ diff }: { diff: ChangedFile }) {
  if (isEmpty(diff)) return <Note>{strings.skillFiles.empty}</Note>;
  if (diff.patch !== null) return <Patch patch={diff.patch} />;
  return <Note>{diff.tooLarge ? t.tooLarge : t.notText}</Note>;
}

function Lines({ patch }: { patch: string }) {
  const { added, removed } = countLines(patch);
  return (
    <span className="shrink-0 text-[0.8125rem] whitespace-nowrap">
      <span className="text-success">+{added}</span>{' '}
      <span className="text-destructive">−{removed}</span>
    </span>
  );
}

function ChangedFileCard({ diff }: { diff: ChangedFile }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className={CARD}>
      <header className="flex items-center gap-2.5 border-b py-2.5 pr-3 pl-4 md:pl-6">
        <h2 id={id} className="min-w-0 flex-1 font-mono text-[0.8125rem] font-semibold break-all">
          <VisibleText text={diff.path} />
        </h2>
        {diff.patch !== null && !isEmpty(diff) && <Lines patch={diff.patch} />}
        <Badge variant={STATUS[diff.status]}>{t.status[diff.status]}</Badge>
      </header>
      <FileBody diff={diff} />
    </section>
  );
}

/** What happened to how many files, then a card for each one that changed. */
export function FileDiffList({ diffs }: { diffs: FileDiff[] }) {
  const changed = diffs.filter(isChanged);
  if (changed.length === 0) return <p className="text-muted-foreground">{t.noChanges}</p>;
  const count = (status: FileDiff['status']) => diffs.filter((d) => d.status === status).length;
  return (
    <div className="flex flex-col gap-6">
      <p className="text-muted-foreground">
        {t.summary({
          added: count('added'),
          modified: count('modified'),
          removed: count('removed'),
          unchanged: count('unchanged'),
        })}
      </p>
      {changed.map((d) => (
        <ChangedFileCard key={d.path} diff={d} />
      ))}
    </div>
  );
}
