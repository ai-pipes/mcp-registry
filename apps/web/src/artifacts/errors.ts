import { isApiError } from '@/api/errors.ts';
import { describeError } from '@/components/ErrorAlert.tsx';

/**
 * Codes whose server message is written for people: every code of the artifacts module
 * (`internal/modules/artifacts/domain/errors.go` `Codes()`) plus the generic request ones.
 */
const ARTIFACT_MESSAGE_CODES: ReadonlySet<string> = new Set([
  'invalid_slug',
  'invalid_path',
  'invalid_frontmatter',
  'missing_entry_file',
  'name_mismatch',
  'duplicate_path',
  'version_conflict',
  'not_found',
  'archived',
  'exists',
  'limit_exceeded',
  'invalid_folder',
  'invalid_policy',
  'invalid_source',
  'not_imported',
  'forbidden',
  'no_pending',
  'unknown_kind',
  'invalid_input',
  'invalid_access',
  'invalid_request',
  'content_refused',
]);

/** The server's message for a refusal of the artifacts API (4xx but 401); the generic text otherwise. */
export function artifactErrorText(error: unknown): string {
  if (
    isApiError(error) &&
    error.status >= 400 &&
    error.status <= 499 &&
    error.status !== 401 &&
    ARTIFACT_MESSAGE_CODES.has(error.code)
  ) {
    return error.message;
  }
  return describeError(error);
}
