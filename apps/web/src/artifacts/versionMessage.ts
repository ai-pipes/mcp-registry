import type { VersionView } from '@mcp/contracts';

/**
 * What the author wrote about a version. The server gives a restored one a message of its own
 * (`Restore` in `internal/modules/artifacts/domain/artifact.go`): that is not the author's, and
 * `restoredFrom` says the same.
 */
export function versionMessage({ message, restoredFrom }: VersionView): string | undefined {
  const byServer = restoredFrom !== null && message === `Rollback to version ${restoredFrom}`;
  return message === null || message === '' || byServer ? undefined : message;
}
