import { useSearchParams } from 'react-router';
import { strings } from '@/strings.ts';
import { NotConnected } from './NotConnected.tsx';

const t = strings.oauth;
const ERRORS: Record<string, string> = t.errors;

/** `/consent/error?code=`: why the gateway could not start the authorization (fixed codes only). */
export function OAuthErrorPage() {
  const [params] = useSearchParams();
  const code = params.get('code') ?? '';
  const text = Object.hasOwn(ERRORS, code) ? ERRORS[code] : undefined;
  return <NotConnected title={t.errorTitle} text={text ?? t.errors.unknown} />;
}
