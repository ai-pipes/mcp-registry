import { FileIcon, FilePlusIcon, Trash2Icon } from 'lucide-react';
import { useState, type ChangeEvent, type FormEvent } from 'react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import type { DraftFile } from './draft.ts';
import { parsePath } from './paths.ts';

const t = strings.editor;

const byPath = (a: DraftFile, b: DraftFile) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0);

function badge(f: DraftFile): string {
  if (f.kind === 'upload') return t.uploaded;
  return f.kind === 'text' ? t.modified : t.unchanged;
}

export interface FilesPanelProps {
  files: DraftFile[];
  /** The entry file (`SKILL.md`): listed first, never removed. */
  entry: string;
  selected: string | undefined;
  onSelect: (path: string) => void;
  /** A new empty text file; the path is normalised and free. */
  onAdd: (path: string) => void;
  /** Files picked from disk, under their normalised paths (replacing files with the same path). */
  onUpload: (files: DraftFile[]) => void;
  onRemove: (path: string) => void;
}

/**
 * The file list of the editor with state badges, "add a file by path", "upload into an optional
 * folder" and remove. Paths are normalised as the server's `ParsePath` does before they are
 * checked, so `./a//b` and `a/b` are the same file.
 */
export function FilesPanel({
  files,
  entry,
  selected,
  onSelect,
  onAdd,
  onUpload,
  onRemove,
}: FilesPanelProps) {
  const [newPath, setNewPath] = useState('');
  const [newPathError, setNewPathError] = useState<string | null>(null);
  const [uploadFolder, setUploadFolder] = useState('');
  const [uploadError, setUploadError] = useState<string | null>(null);

  function add(e: FormEvent) {
    e.preventDefault();
    if (newPath.trim() === '') return setNewPathError(t.pathRequired);
    const parsed = parsePath(newPath.trim());
    if ('error' in parsed) return setNewPathError(parsed.error);
    if (files.some((f) => f.path === parsed.path)) return setNewPathError(t.pathExists);
    onAdd(parsed.path);
    setNewPath('');
    setNewPathError(null);
  }

  function upload(e: ChangeEvent<HTMLInputElement>) {
    const picked = [...(e.target.files ?? [])];
    e.target.value = '';
    if (picked.length === 0) return;
    const folder = uploadFolder.trim();
    const added: DraftFile[] = [];
    for (const file of picked) {
      const parsed = parsePath(folder === '' ? file.name : `${folder}/${file.name}`);
      if ('error' in parsed) return setUploadError(parsed.error);
      added.push({ path: parsed.path, kind: 'upload', file, size: file.size });
    }
    setUploadError(null);
    onUpload(added);
  }

  const sorted = files.toSorted((a, b) =>
    a.path === entry ? -1 : b.path === entry ? 1 : byPath(a, b),
  );

  return (
    <aside className="flex min-w-0 flex-col gap-4 md:border-r md:pr-4">
      <div>
        <h2 className="mb-2 text-sm font-medium">{t.files}</h2>
        <ul className="flex flex-col gap-1">
          {sorted.map((f) => (
            <li key={f.path} className="flex items-center gap-1">
              <button
                type="button"
                aria-current={f.path === selected || undefined}
                onClick={() => onSelect(f.path)}
                className={cn(
                  'flex min-w-0 flex-1 items-center gap-2 rounded-md px-2 py-1 text-left text-sm hover:bg-muted',
                  f.path === selected && 'bg-muted font-medium',
                )}
              >
                <FileIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
                {/* The whole path: two files may differ only at its end. The badge gives way. */}
                <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2">
                  <span title={f.path} className="wrap-anywhere">
                    {f.path}
                  </span>
                  <Badge variant="secondary" className="ml-auto">
                    {badge(f)}
                  </Badge>
                </span>
              </button>
              {f.path !== entry && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t.remove(f.path)}
                  title={t.removeLabel}
                  onClick={() => onRemove(f.path)}
                >
                  <Trash2Icon aria-hidden />
                </Button>
              )}
            </li>
          ))}
        </ul>
      </div>

      <form className="flex flex-col gap-2" onSubmit={add} noValidate>
        <Label htmlFor="new-file-path">{t.newFilePath}</Label>
        <div className="flex flex-wrap gap-2">
          <Input
            id="new-file-path"
            className="flex-1 basis-48"
            value={newPath}
            placeholder={t.newFilePlaceholder}
            spellCheck={false}
            autoComplete="off"
            aria-invalid={newPathError !== null || undefined}
            aria-describedby={newPathError ? 'new-file-error' : undefined}
            onChange={(e) => {
              setNewPath(e.target.value);
              setNewPathError(null);
            }}
          />
          <Button type="submit" variant="outline">
            <FilePlusIcon aria-hidden />
            {t.addFile}
          </Button>
        </div>
        {newPathError && (
          <p id="new-file-error" role="alert" className="text-sm text-destructive">
            {newPathError}
          </p>
        )}
      </form>

      <div className="flex flex-col gap-2">
        <Label htmlFor="upload-folder">{t.uploadFolder}</Label>
        <Input
          id="upload-folder"
          value={uploadFolder}
          placeholder={t.uploadFolderPlaceholder}
          spellCheck={false}
          autoComplete="off"
          onChange={(e) => {
            setUploadFolder(e.target.value);
            setUploadError(null);
          }}
        />
        <Label htmlFor="upload-files">{t.uploadFiles}</Label>
        <Input
          id="upload-files"
          type="file"
          multiple
          aria-invalid={uploadError !== null || undefined}
          aria-describedby={uploadError ? 'upload-error' : undefined}
          onChange={upload}
        />
        {uploadError && (
          <p id="upload-error" role="alert" className="text-sm text-destructive">
            {uploadError}
          </p>
        )}
      </div>
    </aside>
  );
}
