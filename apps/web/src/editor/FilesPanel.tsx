import type { ManifestFile } from '@mcp/contracts';
import { XIcon } from 'lucide-react';
import { Fragment, useId, useRef, type ComponentProps } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Badge } from '@/components/ui/badge';
import { visibleText } from '@/lib/hiddenText.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import type { DraftFile } from './draft.ts';
import { NewFileDialog, UploadDialog } from './FileDialogs.tsx';

const t = strings.editor;

const byPath = (a: DraftFile, b: DraftFile) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0);

const VARIANTS = {
  new: 'success',
  changed: 'brand',
  uploaded: 'brand',
} satisfies Record<keyof typeof t.fileState, ComponentProps<typeof Badge>['variant']>;

/** What became of the file since the version the edit is put over; null for one that is kept. */
function stateOf(f: DraftFile, isInBase: boolean): keyof typeof t.fileState | null {
  if (f.kind === 'kept') return null;
  if (f.kind === 'upload') return 'uploaded';
  return isInBase ? 'changed' : 'new';
}

export interface FilesPanelProps {
  files: DraftFile[];
  /** Of the version the edit is put over. */
  baseFiles: ManifestFile[];
  /** The entry file (`SKILL.md`): listed first, never removed. */
  entry: string;
  selected: string | undefined;
  onSelect: (path: string) => void;
  /** A new empty text file; the path is normalised and free. */
  onAdd: (path: string) => void;
  /** Files picked from disk, under their normalised paths (replacing files with the same path). */
  onUpload: (files: DraftFile[]) => void;
  onRemove: (path: string) => void;
  /** Nothing can be edited; a file can still be looked at. */
  locked: boolean;
}

/**
 * The file list of the editor with what became of each, remove, and the windows for a new file and an
 * upload. Paths are normalised as the server's `ParsePath` does before they are checked, so `./a//b`
 * and `a/b` are the same file.
 */
export function FilesPanel({
  files,
  baseFiles,
  entry,
  selected,
  onSelect,
  onAdd,
  onUpload,
  onRemove,
  locked,
}: FilesPanelProps) {
  const list = useRef<HTMLElement>(null);
  const title = useId();
  const inBase = new Set(baseFiles.map((f) => f.path));
  const sorted = files.toSorted((a, b) =>
    a.path === entry ? -1 : b.path === entry ? 1 : byPath(a, b),
  );
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <nav ref={list} tabIndex={-1} aria-labelledby={title} className="outline-none">
        <h2 id={title} className="px-2.5 py-2 text-[0.8125rem] font-medium text-muted-foreground">
          {t.filesCount(files.length)}
        </h2>
        <ul className="flex flex-col gap-0.5">
          {sorted.map((f) => {
            const state = stateOf(f, inBase.has(f.path));
            return (
              <li key={f.path} className="flex items-center gap-0.5">
                <button
                  type="button"
                  aria-current={f.path === selected || undefined}
                  onClick={() => onSelect(f.path)}
                  className={cn(
                    'flex min-h-9 min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5 rounded-md px-2.5 py-1.5 text-left text-sm hover:bg-muted max-md:min-h-11',
                    f.path === selected && 'bg-muted font-semibold',
                  )}
                >
                  {/* The whole path: two files may differ only at its end. */}
                  <span className="wrap-anywhere">
                    {f.path.split(/(?<=\/)/).map((part, i) => (
                      // A new line begins after a folder, if it can.
                      <Fragment key={i}>
                        {i > 0 && <wbr />}
                        <VisibleText text={part} />
                      </Fragment>
                    ))}
                  </span>{' '}
                  {state && (
                    <Badge variant={VARIANTS[state]} className="h-5 px-2 text-xs">
                      {t.fileState[state]}
                    </Badge>
                  )}
                </button>
                {f.path !== entry && (
                  <HandOverButton
                    heir={list}
                    variant="ghost"
                    size="icon-sm"
                    disabled={locked}
                    focusableWhenDisabled
                    aria-label={t.remove(visibleText(f.path))}
                    title={t.remove(visibleText(f.path))}
                    onClick={() => onRemove(f.path)}
                  >
                    <XIcon aria-hidden />
                  </HandOverButton>
                )}
              </li>
            );
          })}
        </ul>
      </nav>
      <div className="flex flex-wrap gap-2.5">
        <NewFileDialog
          taken={(path) => files.some((f) => f.path === path)}
          onAdd={onAdd}
          locked={locked}
        />
        <UploadDialog entry={entry} onUpload={onUpload} locked={locked} />
      </div>
    </div>
  );
}
