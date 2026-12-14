import type { ArtifactView, VersionView } from '@mcp/contracts';
import { Link } from 'react-router';
import { useArtifactText } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { artifactUrl, ENTRY_FILE } from '@/artifacts/kinds.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Markdown } from '@/components/Markdown.tsx';
import { Badge } from '@/components/ui/badge';
import { Skeleton } from '@/components/ui/skeleton';
import { withoutFrontMatter } from '@/lib/frontMatter.ts';
import { strings } from '@/strings.ts';
import { subagentFields } from './fields.ts';

const t = strings.subagent;

interface SubagentBodyProps {
  slug: string;
  version: VersionView;
  /** The current version's `SUBAGENT.md`; null for an old version, whose prompt is read by number. */
  entry: ArtifactView['entry'];
}

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-baseline gap-2">
      <dt className="w-16 shrink-0 text-muted-foreground">{label}</dt>
      <dd className="flex flex-wrap gap-1">{children}</dd>
    </div>
  );
}

/** A subagent version: model, tools, the skills it loads, and its prompt (untrusted Markdown). */
export function SubagentBody({ slug, version, entry }: SubagentBodyProps) {
  const { tools, model, skills } = subagentFields(version.fields);
  const prompt = useArtifactText(
    'subagent',
    slug,
    ENTRY_FILE.subagent,
    version.number ?? undefined,
    {
      enabled: entry === null && version.number !== null,
    },
  );
  const body = entry?.content ?? prompt.data;

  return (
    <div className="flex flex-col gap-6">
      <dl className="flex flex-col gap-2 text-sm">
        <Row label={t.model}>
          <Badge variant="secondary">{model}</Badge>
        </Row>
        <Row label={t.tools}>
          {tools === null ? (
            <span>{t.allTools}</span>
          ) : (
            tools.map((tool) => (
              <Badge key={tool} variant="outline">
                {tool}
              </Badge>
            ))
          )}
        </Row>
        <Row label={t.skills}>
          {skills.length === 0 ? (
            <span className="text-muted-foreground">{t.noSkills}</span>
          ) : (
            skills.map((s) => (
              <Link
                key={s}
                to={artifactUrl('skill', s)}
                className="text-primary underline underline-offset-4"
              >
                {s}
              </Link>
            ))
          )}
        </Row>
      </dl>
      <section aria-label={t.prompt}>
        {body !== undefined ? (
          <Markdown source={withoutFrontMatter(body)} />
        ) : prompt.isError ? (
          <ErrorAlert message={artifactErrorText(prompt.error)} />
        ) : (
          <Skeleton className="h-40 w-full" />
        )}
      </section>
    </div>
  );
}
