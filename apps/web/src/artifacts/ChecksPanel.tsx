import type { ArtifactKind, ContentFinding } from '@mcp/contracts';
import { TriangleAlertIcon } from 'lucide-react';
import { useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useChecks } from '@/api/artifacts.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';

const t = strings.checks;
/** How many findings are shown at first: the files are under them. */
const FIRST = 5;

type FileHref = (path: string) => string;

function Place({
  finding: { path, line },
  fileHref,
}: {
  finding: ContentFinding;
  fileHref: FileHref | undefined;
}) {
  if (!fileHref) {
    return (
      <code className="text-xs break-all">
        <VisibleText text={path} />
        {line !== null && `:${line}`}
      </code>
    );
  }
  return (
    <Link
      to={fileHref(path)}
      className="break-all text-brand-text underline-offset-4 hover:underline"
    >
      <VisibleText text={path} />
      {line !== null && t.line(line)}
    </Link>
  );
}

/** One finding: its severity, what it is, where and by which rule. */
export function Finding({ finding, fileHref }: { finding: ContentFinding; fileHref?: FileHref }) {
  return (
    <li className="flex items-start gap-2.5">
      <Badge variant={finding.severity === 'high' ? 'destructive' : 'warning'}>
        {t.severity[finding.severity]}
      </Badge>
      <div className="min-w-0 flex-1 wrap-anywhere">
        <p>
          <VisibleText text={finding.description} />
        </p>
        <p className="flex flex-wrap items-baseline gap-x-2.5 text-[0.8125rem] text-muted-foreground">
          <Place finding={finding} fileHref={fileHref} />
          <span>{finding.rule}</span>
        </p>
      </div>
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
  /** Shows only what was surely found in that one, though it may be replaced meanwhile. */
  confirm?: boolean;
  /** Says so when nothing was found (a reviewer wants to know the checks ran). */
  showClean?: boolean;
  /** The address of a file on the page; without it a finding only names its file. */
  fileHref?: FileHref;
}

const useLoadedChecks = ({
  kind,
  slug,
  version,
  pendingId,
  confirm,
}: Pick<ChecksPanelProps, 'kind' | 'slug' | 'version' | 'pendingId' | 'confirm'>) =>
  useLoaded(
    useChecks(kind, slug, version, { pendingId, confirm }),
    [kind, slug, version, pendingId].join('/'),
  );

function Clean({ className }: { className?: string }) {
  return (
    <div className={className}>
      <StatusLabel tone="success">{t.foundNothing}</StatusLabel>
      <p className="text-[0.8125rem] text-muted-foreground">{t.foundNothingHint}</p>
    </div>
  );
}

/** What the content checks found in a version, with the file and the line; nothing when clean. */
export function ChecksPanel({ showClean = false, fileHref, ...of }: ChecksPanelProps) {
  const { data, known, failure } = useLoadedChecks(of);
  const panel = useRef<HTMLElement>(null);
  const [all, setAll] = useState(false);
  if (data === undefined || data.findings.length === 0) {
    if (failure) {
      return (
        <div className="flex gap-2.5 rounded-xl bg-warning-muted px-4.5 py-3.5">
          <TriangleAlertIcon aria-hidden className="mt-0.5 size-4.5 shrink-0 text-warning" />
          <p role="status" className="min-w-0">
            {t.failed(artifactErrorText(failure))}
          </p>
        </div>
      );
    }
    return known && showClean ? <Clean className="flex flex-wrap items-center gap-x-2" /> : null;
  }
  const { high, warnings, findings } = data;
  const total = high + warnings;
  // The high ones come first.
  const shown = all ? findings : findings.slice(0, FIRST);
  const more = shown.length < findings.length;
  return (
    <section
      ref={panel}
      tabIndex={-1}
      aria-label={t.title}
      className={cn(CARD, 'outline-none flex flex-col gap-3 px-4 py-5 md:px-6')}
    >
      <h2 className={cn(PANEL_TITLE, 'flex items-center gap-2.5')}>
        <TriangleAlertIcon aria-hidden className="size-4.5 shrink-0 text-warning" />
        <span>
          {t.title}: {t.summary(high, warnings)}
        </span>
      </h2>
      <ul className="flex flex-col gap-3">
        {shown.map((f, i) => (
          <Finding key={i} finding={f} {...(fileHref && { fileHref })} />
        ))}
      </ul>
      {more && (
        <HandOverButton
          type="button"
          variant="outline"
          className="self-start"
          heir={panel}
          onClick={() => setAll(true)}
        >
          {t.showAll(findings.length)}
        </HandOverButton>
      )}
      <div className="text-[0.8125rem] text-muted-foreground">
        {!more && findings.length < total && <p>{t.truncated(findings.length, total)}</p>}
        <p>{t.hint}</p>
      </div>
    </section>
  );
}

/** That the checks found nothing in a version; nothing as long as that is not known. */
export function ChecksClean(of: { kind: ArtifactKind; slug: string; version: number }): ReactNode {
  const { known } = useLoadedChecks(of);
  return known?.findings.length === 0 ? <Clean /> : null;
}
