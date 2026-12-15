import type { ArtifactKind, ManifestFile } from '@mcp/contracts';
import { fileUrl, useArtifactText } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Markdown } from '@/components/Markdown.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { withoutFrontMatter } from '@/lib/frontMatter.ts';
import { strings } from '@/strings.ts';

interface FileViewProps {
  kind: ArtifactKind;
  slug: string;
  version: number;
  file: ManifestFile;
  /** The text of the file when the page already has it (the current version's entry file). */
  content: string | undefined;
  /** An old version is viewed: relative Markdown links keep it. */
  old: boolean;
}

const t = strings.skillFiles;

/**
 * One file of a version: Markdown rendered (sanitized), other text as `<pre>`, a binary as a
 * download link; the bytes are never framed or navigated to.
 */
export function FileView({ kind, slug, version, file, content, old }: FileViewProps) {
  const showsText = !file.binary && file.size > 0;
  const text = useArtifactText(kind, slug, file.path, version, {
    enabled: showsText && content === undefined,
  });

  if (file.binary) {
    return (
      <div className="flex flex-col items-start gap-2 text-sm">
        <p className="text-muted-foreground">{t.binary}</p>
        <a
          href={fileUrl(kind, slug, file.path, version)}
          download
          className="text-primary underline underline-offset-4"
        >
          {t.download}
        </a>
      </div>
    );
  }
  if (file.size === 0) return <p className="text-sm text-muted-foreground">{t.empty}</p>;

  const body = content ?? text.data;
  if (body === undefined) {
    if (text.isError) return <ErrorAlert message={artifactErrorText(text.error)} />;
    return <Skeleton className="h-40 w-full" />;
  }
  if (/\.md$/i.test(file.path)) {
    const dir = file.path.includes('/') ? file.path.slice(0, file.path.lastIndexOf('/')) : '';
    return (
      <Markdown
        source={withoutFrontMatter(body)}
        files={{ kind, slug, version, dir, pinVersion: old }}
      />
    );
  }
  return (
    <pre className="overflow-x-auto rounded-md border bg-muted p-3 text-sm whitespace-pre-wrap break-words">
      <VisibleText text={body} />
    </pre>
  );
}
