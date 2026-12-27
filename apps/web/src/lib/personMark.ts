interface PersonMark {
  has: (userId: string) => boolean;
  set: (userId: string, on: boolean) => void;
}

/** A yes or no kept in the browser only, for each person of it. */
function personMark(prefix: string): PersonMark {
  /** What was chosen in this tab when storage refused to keep it. */
  const unsaved = new Map<string, boolean>();
  return {
    has(userId) {
      const here = unsaved.get(userId);
      if (here !== undefined) return here;
      try {
        return localStorage.getItem(prefix + userId) !== null;
      } catch {
        return false;
      }
    },
    set(userId, on) {
      try {
        if (on) localStorage.setItem(prefix + userId, '1');
        else localStorage.removeItem(prefix + userId);
        unsaved.delete(userId);
      } catch {
        unsaved.set(userId, on);
      }
    },
  };
}

/** The person left the guide on Home. */
export const guideSkipped = personMark('mcp-guide-skipped:');

/**
 * The person's agents have made a call. The server forgets it when it deletes old calls, and the
 * person is no newcomer then.
 */
export const callsSeen = personMark('mcp-calls-seen:');
