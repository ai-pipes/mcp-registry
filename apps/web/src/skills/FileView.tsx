import type { ArtifactKind, ManifestFile } from '@mcp/contracts';
import { useRef } from 'react';
import { fileUrl, useArtifactText } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { ListAlert } from '@/components/ListAlert.tsx';
import { Markdown } from '@/components/Markdown.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { withoutFrontMatter } from '@/lib/frontMatter.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { FileCard } from './FileCard.tsx';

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

/** What is in a file, `source` being its text: Markdown rendered (sanitized), other text as `<pre>`. */
function Text({
  kind,
  slug,
  version,
  file,
  old,
  source,
}: Omit<FileViewProps, 'content'> & { source: string }) {
  if (/\.md$/i.test(file.path)) {
    const dir = file.path.includes('/') ? file.path.slice(0, file.path.lastIndexOf('/')) : '';
    return (
      <Markdown
        source={withoutFrontMatter(source)}
        // A subagent is one file: a relative link in it leads nowhere.
        files={kind === 'skill' ? { kind, slug, version, dir, pinVersion: old } : undefined}
      />
    );
  }
  return (
    <pre className="font-mono text-[0.8125rem] whitespace-pre-wrap wrap-anywhere">
      <VisibleText text={source} />
    </pre>
  );
}

/**
 * One file of a version in a card. A binary is only downloaded: its bytes are never framed or
 * navigated to.
 */
export function FileView({ content, ...shown }: FileViewProps) {
  const { kind, slug, version, file } = shown;
  const showsText = !file.binary && file.size > 0;
  const href = fileUrl(kind, slug, file.path, version);
  const card = useRef<HTMLElement>(null);
  const text = useLoaded(
    useArtifactText(kind, slug, file.path, version, {
      enabled: showsText && content === undefined,
    }),
    href,
  );
  const source = showsText ? (content ?? text.data) : undefined;

  return (
    <FileCard ref={card} path={file.path} href={href} source={source}>
      {!showsText ? (
        <p className="text-muted-foreground">{file.binary ? t.binary : t.empty}</p>
      ) : source !== undefined ? (
        <Text {...shown} source={source} />
      ) : text.failure ? (
        <ListAlert
          title={t.failed}
          message={artifactErrorText(text.failure)}
          {...text.retry}
          results={card}
        />
      ) : (
        <Skeleton className="h-40 w-full" />
      )}
    </FileCard>
  );
}
