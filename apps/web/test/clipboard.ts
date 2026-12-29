import { vi } from 'vite-plus/test';

/**
 * A page over plain http on a LAN address: the browser gives it no clipboard. After
 * `userEvent.setup()`, which puts one into jsdom; undone by `vi.restoreAllMocks()`.
 */
export function withoutClipboard() {
  const browser: { clipboard: Clipboard | undefined } = navigator;
  return vi.spyOn(browser, 'clipboard', 'get').mockReturnValue(undefined);
}
