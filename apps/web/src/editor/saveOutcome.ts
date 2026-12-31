import type {
  ArtifactKind,
  ArtifactView,
  ContentChecks,
  ManifestFile,
  VersionView,
} from '@mcp/contracts';
import { useState } from 'react';
import { useNavigate } from 'react-router';
import { useCreateArtifact, usePublishVersion } from '@/api/artifactMutations.ts';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { artifactUrl, isSlug } from '@/artifacts/kinds.ts';
import { notify } from '@/lib/notify.ts';
import { useStillHere } from '@/lib/useStillHere.ts';
import { strings } from '@/strings.ts';
import { buildUpload } from './buildUpload.ts';
import type { Draft, DraftFile } from './draft.ts';
import { checkLimits } from './limits.ts';
import type { EditorDraft } from './useEditorDraft.ts';

const t = strings.editor;

/** Someone else published while the edit was open (`version_conflict`). */
export interface Conflict {
  /** The version the edit started from. */
  base: number;
  /** The artifact's current version now, and its manifest. */
  latest: number;
  latestFiles: ManifestFile[];
  /** Kept paths `latest` no longer has that cannot be turned into text (binary). */
  missing: string[];
}

/** The field a refusal of a create belongs to, with its text; null for the form alert. */
export function fieldOf(
  error: unknown,
  slugTaken: string,
): { field: 'slug' | 'folder'; text: string } | null {
  if (!isApiError(error)) return null;
  if (error.code === 'exists') return { field: 'slug', text: slugTaken };
  if (error.code === 'invalid_slug') return { field: 'slug', text: artifactErrorText(error) };
  if (error.code === 'invalid_request' && error.message.startsWith('slug: ')) {
    return { field: 'slug', text: error.message };
  }
  if (error.code === 'invalid_request' && error.message.startsWith('folder: ')) {
    return { field: 'folder', text: error.message };
  }
  return null;
}

/**
 * The toast after a save: a pending version (review folder) never shows a number; what the content
 * checks found follows.
 */
export function savedMessage(
  version: VersionView,
  isNew: boolean,
  created: string,
  checks?: ContentChecks,
): string {
  const saved = outcome(version, isNew, created);
  if (checks === undefined || checks.high + checks.warnings === 0) return saved;
  const found = strings.checks.found(strings.checks.summary(checks.high, checks.warnings));
  return `${saved}. ${found}`;
}

function outcome(version: VersionView, isNew: boolean, created: string): string {
  if (version.state === 'published' && version.number !== null) {
    return isNew ? created : t.saved(version.number);
  }
  return strings.artifacts.submittedForReview;
}

export interface ArtifactSaveOptions {
  kind: ArtifactKind;
  /** Undefined on the "new" page. */
  slug: string | undefined;
  drafts: EditorDraft;
  /** Toast of a published create. */
  created: string;
  /** Under the slug field when the slug is taken. */
  slugTaken: string;
  /** Reads the artifact again (after a version conflict). */
  reload?: (() => Promise<ArtifactView>) | undefined;
}

/**
 * Saving an editor's file set: client checks (slug and folder of a new artifact, size limits),
 * the draft stored before the request, then create or publish. Success removes the draft, says
 * what happened and opens the artifact; a 401 leaves everything to the sign-in page; a
 * `version_conflict` reads the artifact again and becomes `conflict`; other refusals go under
 * their field or into the form alert.
 */
export function useArtifactSave({
  kind,
  slug,
  drafts,
  created,
  slugTaken,
  reload,
}: ArtifactSaveOptions) {
  const isNew = slug === undefined;
  const navigate = useNavigate();
  const stillHere = useStillHere();
  const create = useCreateArtifact(kind);
  const publish = usePublishVersion(kind, slug ?? '');
  const [saving, setSaving] = useState(false);
  const [slugError, setSlugError] = useState<string | null>(null);
  const [folderError, setFolderError] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [conflict, setConflict] = useState<Conflict | null>(null);

  /**
   * Saves `files` on top of `base` (undefined for a new artifact); the rest comes from the draft.
   * `changed` is what the caller has just set: the draft of the last commit does not have it yet.
   */
  async function save(
    files: DraftFile[],
    base: number | undefined,
    changed: Partial<Draft> = {},
  ): Promise<void> {
    // Given up while the caller was reading.
    if (drafts.doneRef.current) return;
    const draft = { ...drafts.latest(), ...changed };
    const folder = draft.folder ?? '';
    setFormError(null);
    if (isNew) {
      // Both at once: they are apart on the page.
      const slugRefusal = draft.slug === '' ? t.slugRequired : t.slugInvalid;
      const badSlug = !isSlug(draft.slug);
      if (badSlug) setSlugError(slugRefusal);
      if (folder === '') setFolderError(t.folderRequired);
      if (badSlug || folder === '') return;
    }
    const limit = checkLimits(files, kind);
    if (limit !== null) return setFormError(limit);
    setSaving(true);
    setSlugError(null);
    setFolderError(null);
    drafts.store({ ...draft, files, ...(base === undefined ? {} : { baseVersion: base }) });
    try {
      const { message } = draft;
      const result = isNew
        ? await create.mutateAsync(buildUpload({ slug: draft.slug, folder, message, files }))
        : await publish.mutateAsync(
            buildUpload({ ...(base === undefined ? {} : { baseVersion: base }), message, files }),
          );
      drafts.finish();
      notify.success(savedMessage(result.version, isNew, created, result.checks));
      // Who has left meanwhile is not taken from where they are.
      if (stillHere()) await navigate(artifactUrl(kind, result.slug));
    } catch (e) {
      if (isApiError(e) && e.status === 401) return; // the sign-in page shows in place
      if (
        !isNew &&
        base !== undefined &&
        reload &&
        isApiError(e) &&
        e.code === 'version_conflict'
      ) {
        try {
          const latest = await reload();
          if (latest.version === null || latest.current === null) {
            setFormError(artifactErrorText(e));
          } else {
            setConflict({
              base,
              latest: latest.version,
              latestFiles: latest.current.files,
              missing: [],
            });
          }
        } catch (loadError) {
          setFormError(artifactErrorText(loadError));
        }
        return;
      }
      const field = isNew ? fieldOf(e, slugTaken) : null;
      if (field?.field === 'slug') setSlugError(field.text);
      else if (field?.field === 'folder') setFolderError(field.text);
      else setFormError(artifactErrorText(e));
    } finally {
      setSaving(false);
    }
  }

  return {
    save,
    saving,
    setSaving,
    slugError,
    setSlugError,
    folderError,
    setFolderError,
    formError,
    setFormError,
    conflict,
    setConflict,
  };
}
