// Characters a reader cannot see, or that change the order of what is shown. Reviewers must see
// them: agents read them all the same. The server's content checks judge them; here they are only
// made visible, so the few legitimate places are told apart more simply.

/** Scripts whose spelling needs the zero-width joiner and non-joiner. */
const JOINING = [
  'Arabic',
  'Syriac',
  'Mongolian',
  'Devanagari',
  'Bengali',
  'Gurmukhi',
  'Gujarati',
  'Oriya',
  'Tamil',
  'Telugu',
  'Kannada',
  'Malayalam',
  'Sinhala',
  'Khmer',
  'Myanmar',
]
  .map((s) => String.raw`\p{Script=${s}}`)
  .join('');

const HIDDEN_SOURCE = [
  // Controls but tab and line feed; a carriage return only where it does not end a line.
  String.raw`[\0-\x08\x0B\x0C\x0E-\x1F\x7F-\x9F]|\r(?!\n|$)`,
  // Direction marks and controls, separators, invisible operators, fillers, shorthand and music controls.
  String.raw`[\u00AD\u034F\u061C\u115F\u1160\u17B4\u17B5\u180E\u200E\u200F\u2028-\u202E\u2060-\u206F\u3164\uFFA0\uFFF0-\uFFFB]`,
  String.raw`[\u{1BCA0}-\u{1BCA3}\u{1D173}-\u{1D17A}]`,
  // A byte order mark but the one that starts a file.
  String.raw`(?<=[\s\S])\uFEFF`,
  // Zero-width space but between words of scripts written without spaces.
  String.raw`(?<![\p{Script=Thai}\p{Script=Lao}\p{Script=Khmer}\p{Script=Myanmar}])\u200B`,
  // Joiners but in the scripts above and inside an emoji.
  String.raw`(?<![${JOINING}])\u200C`,
  String.raw`(?<![${JOINING}\p{Extended_Pictographic}\p{Emoji_Modifier}\uFE0F])\u200D`,
  String.raw`(?<=[\p{Extended_Pictographic}\p{Emoji_Modifier}\uFE0F])\u200D(?!\p{Extended_Pictographic})`,
  // Variation selectors but after a character that has variants.
  String.raw`(?<!\p{Emoji})[\uFE0E\uFE0F]`,
  String.raw`(?<![\p{Script=Han}\p{Script=Myanmar}\p{Sm}])[\uFE00-\uFE0D]`,
  String.raw`(?<!\p{Script=Mongolian})[\u180B-\u180D\u180F]`,
  String.raw`(?<!\p{Script=Han})[\u{E0100}-\u{E01EF}]`,
  // Tag characters but in the flag of a region (England, Scotland, Wales…).
  String.raw`(?<!\u{1F3F4}[\u{E0030}-\u{E0039}\u{E0061}-\u{E007A}]{0,5})[\u{E0000}-\u{E007F}]`,
  String.raw`[\u{E0080}-\u{E00FF}\u{E01F0}-\u{E0FFF}]`,
].join('|');

/** Matches one hidden character; a new object per use, for `lastIndex` is state. */
export const hiddenCharacter = () => new RegExp(HIDDEN_SOURCE, 'gu');

/** `U+202E`, as the server's findings write it. */
export const codePointName = (code: number) =>
  `U+${code.toString(16).toUpperCase().padStart(4, '0')}`;

/** A part of a text: shown as it is, or the hidden characters (a whole run) it stands for. */
export type TextPart = string | { hidden: string };

/** The names a run shows; a longer one is cut and says how many characters it has. */
const MAX_NAMES = 8;
/** Beyond this many runs the rest is written into the text, so a hostile file cannot flood the page. */
const MAX_RUNS = 2000;

function runName(codes: number[]): string {
  const names = codes.slice(0, MAX_NAMES).map(codePointName).join(' ');
  return codes.length > MAX_NAMES ? `${names} … ×${codes.length}` : names;
}

/** Splits `text` at its hidden characters; one part, the text itself, when there are none. */
export function splitHidden(text: string): TextPart[] {
  const parts: TextPart[] = [];
  let shown = 0; // the end of what is already in parts
  let codes: number[] = [];
  let end = -1; // where the current run ends
  let runs = 0;
  let rest = '';
  const push = (part: TextPart) => {
    if (runs <= MAX_RUNS) parts.push(part);
    else rest += typeof part === 'string' ? part : `[${part.hidden}]`;
  };
  const closeRun = () => {
    if (codes.length === 0) return;
    runs += 1;
    push({ hidden: runName(codes) });
    codes = [];
  };
  for (const match of text.matchAll(hiddenCharacter())) {
    if (match.index !== end) {
      closeRun();
      if (match.index > shown) push(text.slice(shown, match.index));
    }
    codes.push(match[0].codePointAt(0) ?? 0);
    end = match.index + match[0].length;
    shown = end;
  }
  closeRun();
  if (shown < text.length) push(text.slice(shown));
  if (rest !== '') parts.push(rest);
  return parts;
}

/** `text` as `VisibleText` shows it, for an attribute, which can hold no elements. */
export const visibleText = (text: string): string =>
  splitHidden(text)
    .map((part) => (typeof part === 'string' ? part : part.hidden))
    .join('');
