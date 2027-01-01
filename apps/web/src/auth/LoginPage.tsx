import { useSearchParams } from 'react-router';
import { useAuthMethods } from '@/api/queries.ts';
import { Bar } from '@/components/Bar.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { SoloActions, SoloLoading, SoloPage } from '@/components/SoloPage.tsx';
import { buttonVariants } from '@/components/ui/button';
import { CopyBlock, CopyGroup } from '@/home/CopyBlock.tsx';
import { strings } from '@/strings.ts';

const t = strings.login;

const DEFAULT_RETURN = '/';

/**
 * Only an in-app path may be a return target: one leading `/`, no `//host`, no backslash or
 * control characters (browsers strip tabs/newlines, turning `/\t/host` into `//host`).
 */
function safeReturnTo(path: string): string {
  if (!path.startsWith('/') || path.startsWith('//')) return DEFAULT_RETURN;
  // oxlint-disable-next-line no-control-regex -- control characters are exactly what we reject
  if (/[\\\u0000-\u001f\u007f]/.test(path)) return DEFAULT_RETURN;
  return path;
}

/**
 * Shown instead of any page for a signed-out visitor. The only way in is the OIDC provider: the button
 * is a plain link to `/api/auth/login`, which redirects there and brings the visitor back to
 * `returnTo`. A failed login comes back as `/?loginError=<code>` (a fixed set of codes).
 */
export function LoginPage({
  returnTo,
  sessionEnded = false,
  replaces = false,
}: {
  returnTo: string;
  sessionEnded?: boolean;
  /** It took the place of another page, which went with the focus in it. */
  replaces?: boolean;
}) {
  const [params] = useSearchParams();
  const methods = useAuthMethods();
  if (methods.isPending) return <SoloLoading />;
  // No answer is treated as SSO: the button is the safe default.
  const way = methods.data?.oidc !== false ? 'sso' : methods.data.links ? 'link' : 'nobody';
  const code = params.get('loginError');
  const href = `/api/auth/login?returnTo=${encodeURIComponent(safeReturnTo(returnTo))}`;
  return (
    <SoloPage
      title={t.title}
      takesFocus={replaces}
      notice={code === null && sessionEnded && <Bar>{t.sessionEnded[way]}</Bar>}
    >
      {code !== null && (
        <ErrorAlert
          title={t.errorTitle}
          message={Object.hasOwn(t.errors, code) ? t.errors[code] : t.errors['unknown']}
        />
      )}
      {way === 'sso' && (
        <>
          <p className="text-muted-foreground">{t.hint}</p>
          <SoloActions>
            <a href={href} className={buttonVariants()}>
              {t.submit}
            </a>
          </SoloActions>
        </>
      )}
      {way === 'link' && (
        <>
          <p>{t.localHint}</p>
          <CopyGroup>
            <CopyBlock label={t.localCommandLabel} value={t.localCommand} />
          </CopyGroup>
          <p className="text-[0.8125rem] text-muted-foreground">
            <code className="font-mono">{t.localSub}</code> {t.localNote}
          </p>
        </>
      )}
      {way === 'nobody' && (
        <p>
          <b className="font-semibold">{t.nobodyTitle}</b> {t.nobodyHint}
        </p>
      )}
    </SoloPage>
  );
}
