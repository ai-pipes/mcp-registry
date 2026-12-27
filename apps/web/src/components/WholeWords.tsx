/**
 * Text whose lines break at spaces: a browser also breaks after the hyphens and slashes of a flag, an
 * address or a name. A word longer than the line is still broken. The text itself stays as it is, so
 * a selection copies it exactly.
 */
export function WholeWords({ text }: { text: string }) {
  return text.split(/(\s+)/).map((word, i) =>
    /[-/]/.test(word) ? (
      <span key={i} className="inline-block max-w-full wrap-anywhere">
        {word}
      </span>
    ) : (
      word
    ),
  );
}
