import type { ConnectService } from '@/connections/ConnectDialog.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import type { Service } from './services.ts';

const t = strings.catalog;
const c = strings.connections;

/** The button that signs a person in to a service: what is on it and its accessible name. */
export function signInTexts({ name, state, authKind }: Service) {
  const shown = visibleText(name);
  if (state === 'missing') return { label: c.connect, aria: c.connectAria(shown) };
  if (state === 'ready' && authKind === 'pat_user') {
    return { label: c.dialog.replace, aria: c.dialog.replaceTitle(shown) };
  }
  return { label: t.signInAgain, aria: t.signInAgainAria(shown) };
}

/** What the sign-in dialog needs; null for a service that has no sign-in of the person's own. */
export function toConnect({ slug, name, state, authKind }: Service): ConnectService | null {
  if (!authKind || state === 'shared' || state === 'unknown') return null;
  return { slug, name, authKind, status: state };
}
