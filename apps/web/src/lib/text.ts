const encoder = new TextEncoder();

/** Code points, as the server counts lengths (`utf8.RuneCountInString`), not UTF-16 units. */
export function codePoints(s: string): number {
  let n = 0;
  for (const _ of s) n += 1;
  return n;
}

/** UTF-8 bytes of a text, as the server stores it. */
export const utf8Size = (text: string): number => encoder.encode(text).length;
