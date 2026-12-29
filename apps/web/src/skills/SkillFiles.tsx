import type { ArtifactKind, ArtifactView, ManifestFile } from '@mcp/contracts';
import { useSearchParams } from 'react-router';
import { ENTRY_FILE } from '@/artifacts/kinds.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { FileTree, sortFiles } from './FileTree.tsx';
import { FileView } from './FileView.tsx';

interface SkillFilesProps {
  kind: ArtifactKind;
  slug: string;
  /** The version shown; every file is read with it, never as "current". */
  version: number;
  files: ManifestFile[];
  /** The current version's entry file, already loaded; null for an old version. */
  entry: ArtifactView['entry'];
  /** An old version is viewed (`?version=N` other than the current one). */
  old: boolean;
}

/** The files of a version, when there are several, and the selected file (`?file=`, default `SKILL.md`). */
export function SkillFiles({ kind, slug, version, files, entry, old }: SkillFilesProps) {
  const [params] = useSearchParams();
  const entryPath = ENTRY_FILE[kind];
  const sorted = sortFiles(files, entryPath);
  const path = params.get('file') ?? entryPath;
  const file = sorted.find((f) => f.path === path);

  const searchFor = (target: string) => {
    const next = new URLSearchParams(params);
    next.set('file', target);
    return `?${next.toString()}`;
  };

  // For one file there is nothing to choose, but an address with another one needs a way out.
  const choose = sorted.length > 1 || file === undefined;

  return (
    <div
      className={cn('grid items-start gap-4', choose && 'md:grid-cols-[12.25rem_minmax(0,1fr)]')}
    >
      {choose && <FileTree files={sorted} selected={file?.path} searchFor={searchFor} />}
      <div className="min-w-0">
        {file === undefined ? (
          <p className="text-muted-foreground">{strings.skillFiles.noFile}</p>
        ) : (
          <FileView
            kind={kind}
            slug={slug}
            version={version}
            file={file}
            old={old}
            content={entry !== null && entry.path === file.path ? entry.content : undefined}
          />
        )}
      </div>
    </div>
  );
}
