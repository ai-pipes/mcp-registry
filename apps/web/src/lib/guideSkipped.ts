const PREFIX = 'mcp-guide-skipped:';

/** What was chosen in this tab when storage refused to keep it. */
const unsaved = new Map<string, boolean>();

/** Whether the person left the guide on Home. Kept in the browser only, for each person of it. */
export function isGuideSkipped(userId: string): boolean {
  const here = unsaved.get(userId);
  if (here !== undefined) return here;
  try {
    return localStorage.getItem(PREFIX + userId) !== null;
  } catch {
    return false;
  }
}

export function setGuideSkipped(userId: string, skipped: boolean): void {
  try {
    if (skipped) localStorage.setItem(PREFIX + userId, '1');
    else localStorage.removeItem(PREFIX + userId);
    unsaved.delete(userId);
  } catch {
    unsaved.set(userId, skipped);
  }
}
