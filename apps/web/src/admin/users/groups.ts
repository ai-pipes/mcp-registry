/** Groups typed as one comma-separated line: each trimmed, empty ones dropped (the server drops repeats). */
export function parseGroups(text: string): string[] {
  return text
    .split(',')
    .map((g) => g.trim())
    .filter((g) => g !== '');
}

/** The groups as the editor shows them. */
export function formatGroups(groups: string[]): string {
  return groups.join(', ');
}
