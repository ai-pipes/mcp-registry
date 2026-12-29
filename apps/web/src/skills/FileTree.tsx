import type { ManifestFile } from '@mcp/contracts';
import { Link } from 'react-router';
import { VisibleText } from '@/components/VisibleText.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

/** `SKILL.md` first, then by path (code-unit order, so it never depends on the locale). */
export function sortFiles(files: ManifestFile[], entryPath: string): ManifestFile[] {
  return files.toSorted((a, b) => {
    if (a.path === entryPath) return -1;
    if (b.path === entryPath) return 1;
    return a.path < b.path ? -1 : a.path > b.path ? 1 : 0;
  });
}

interface FileTreeProps {
  files: ManifestFile[];
  selected: string | undefined;
  /** The query string that opens `path`, keeping the page's other parameters. */
  searchFor: (path: string) => string;
}

/** The files of a version as links; the selected one is `aria-current`. */
export function FileTree({ files, selected, searchFor }: FileTreeProps) {
  return (
    <nav aria-label={strings.skillFiles.files}>
      <p className="px-2.5 pb-2 text-[0.8125rem] font-medium text-muted-foreground">
        {strings.skillFiles.count(files.length)}
      </p>
      <ul className="flex flex-col gap-0.5 text-sm">
        {files.map((f) => (
          <li key={f.path}>
            <Link
              to={{ search: searchFor(f.path) }}
              aria-current={f.path === selected ? 'true' : undefined}
              className={cn(
                'block rounded-sm px-2.5 py-1.75 break-all hover:bg-muted',
                f.path === selected && 'bg-muted font-semibold',
              )}
            >
              <VisibleText text={f.path} />
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}
