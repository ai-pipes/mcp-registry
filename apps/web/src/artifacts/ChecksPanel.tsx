import type { ArtifactKind, ContentFinding } from '@mcp/contracts';
import { TriangleAlertIcon } from 'lucide-react';
import { useChecks } from '@/api/artifacts.ts';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';

const t = strings.checks;

/** One finding: its severity, where it is, what it is and the rule. */
export function Finding({ finding }: { finding: ContentFinding }) {
  return (
    <li className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <Badge variant={finding.severity === 'high' ? 'destructive' : 'secondary'}>
        {t.severity[finding.severity]}
      </Badge>
      <code className="text-xs break-all">
        <VisibleText text={finding.path} />
        {finding.line !== null && `:${finding.line}`}
      </code>
      <span>
        <VisibleText text={finding.description} />
      </span>
      <span className="text-xs text-muted-foreground">{finding.rule}</span>
    </li>
  );
}

interface ChecksPanelProps {
  kind: ArtifactKind;
  slug: string;
  /** A published version or the pending one. */
  version: number | 'pending';
  /** Which pending version is meant: its successor never shows these findings. */
  pendingId?: string | undefined;
  /** Says so when nothing was found (a reviewer wants to know the checks ran). */
  showClean?: boolean;
}

/** What the content checks found in a version, with the file and the line; nothing when clean. */
export function ChecksPanel({
  kind,
  slug,
  version,
  pendingId,
  showClean = false,
}: ChecksPanelProps) {
  const checks = useChecks(kind, slug, version, { pendingId });
  if (checks.isError) {
    return (
      <p role="status" className="text-sm text-muted-foreground">
        {t.failed(artifactErrorText(checks.error))}
      </p>
    );
  }
  if (checks.data === undefined) return null;
  const { high, warnings, findings } = checks.data;
  if (findings.length === 0) {
    return showClean ? <p className="text-sm text-muted-foreground">{t.clean}</p> : null;
  }
  const total = high + warnings;
  return (
    <section
      aria-label={t.title}
      className="flex flex-col gap-2 rounded-md border bg-muted/50 p-3 text-sm"
    >
      <h2 className="flex items-center gap-2 font-medium">
        <TriangleAlertIcon aria-hidden className="size-4" />
        {t.title}: {t.summary(high, warnings)}
      </h2>
      <p className="text-muted-foreground">{t.hint}</p>
      <ul className="flex max-h-80 flex-col gap-1.5 overflow-y-auto">
        {findings.map((f, i) => (
          <Finding key={i} finding={f} />
        ))}
      </ul>
      {findings.length < total && (
        <p className="text-muted-foreground">{t.truncated(findings.length, total)}</p>
      )}
    </section>
  );
}
