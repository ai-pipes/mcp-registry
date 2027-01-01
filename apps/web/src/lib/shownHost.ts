import { splitHidden } from './hiddenText.ts';

/**
 * A host (with its port, as written) in the form the browser goes to: a Cyrillic letter that looks
 * like a Latin one becomes `xn--…`. One with hidden characters, or that is no host, stays as it is,
 * for `VisibleText` to show what is in it.
 */
export function shownHost(host: string): string {
  const port = /:\d+$/.exec(host)?.[0] ?? '';
  const name = host.slice(0, host.length - port.length);
  if (/^[\x21-\x7e]*$/.test(name)) return host;
  if (splitHidden(name).some((part) => typeof part !== 'string')) return host;
  // The port is kept apart: URL drops the usual one of the scheme.
  let url: URL;
  try {
    url = new URL(`https://${name}`);
  } catch {
    return host;
  }
  // More than a host would be cut off in silence.
  if (url.href !== `https://${url.hostname}/`) return host;
  return url.hostname + port;
}

/** An address with its host as `shownHost` has it; the rest as written. */
export function shownAddress(address: string): string {
  const [, scheme, host, rest] = /^([a-z][a-z\d+.-]*:\/\/)([^/?#\\]*)(.*)$/is.exec(address) ?? [];
  if (scheme === undefined || host === undefined) return address;
  return scheme + shownHost(host) + (rest ?? '');
}
