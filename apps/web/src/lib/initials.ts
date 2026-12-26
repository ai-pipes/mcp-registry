/** What a reader takes for the first character: an emoji or a letter with its accents stays whole. */
function firstCharacter(word: string): string {
  // Made here and not once for the module: where a browser lacks it, only this may suffer.
  if (!('Segmenter' in Intl) || !Intl.Segmenter) return Array.from(word)[0] ?? '';
  const [first] = new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(word);
  return first?.segment ?? '';
}

/** One or two letters for a person: of the first and the last word of the name. */
export function initials(name: string): string {
  const words = name.split(/\s+/).filter(Boolean);
  const shown = words.length > 1 ? [words[0], words.at(-1)] : words;
  return (
    shown
      .map((word) => firstCharacter(word ?? ''))
      .join('')
      .toUpperCase() || '?'
  );
}
