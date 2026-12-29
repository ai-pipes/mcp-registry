import { useState } from 'react';

/**
 * Puts `value` in the clipboard. `navigator.clipboard` needs a secure context (HTTPS or localhost);
 * where it is missing or refuses, `failed` is set until a copy succeeds and `onFail` is the place to
 * select the text for the person. Answers whether the value was copied.
 */
export function useCopy(
  value: string,
  onFail?: () => void,
): { copy: () => Promise<boolean>; failed: boolean } {
  const [failed, setFailed] = useState(false);

  async function copy() {
    try {
      // `clipboard` is undefined outside secure contexts, which the try turns into a failure.
      await navigator.clipboard.writeText(value);
    } catch {
      setFailed(true);
      onFail?.();
      return false;
    }
    setFailed(false);
    return true;
  }

  return { copy, failed };
}
