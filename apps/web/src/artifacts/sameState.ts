interface State {
  revision?: number | undefined;
  status: string;
}

/**
 * Whether an artifact or a folder is as it was, in whatever may be on the screen of it. Without
 * revisions (a server of an earlier 3.x) only whether it is archived is compared here.
 */
export const sameState = (a: State, b: State): boolean =>
  a.revision !== undefined && b.revision !== undefined
    ? a.revision === b.revision
    : a.status === b.status;
