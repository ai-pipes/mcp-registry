import type { ArtifactView, VersionView } from '@mcp/contracts';

export type Published = ArtifactView & { version: number };
export const isPublished = (view: ArtifactView): view is Published => view.version !== null;

/** A published version; a waiting or rejected one has no number. */
export type Numbered = VersionView & { number: number };
export const hasNumber = (v: VersionView): v is Numbered => v.number !== null;
