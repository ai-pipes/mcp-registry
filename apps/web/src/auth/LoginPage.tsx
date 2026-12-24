import { useSearchParams } from 'react-router';
import { useAuthMethods } from '@/api/queries.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { useSystemTheme } from '@/lib/useSystemTheme.ts';
import { strings } from '@/strings.ts';

const DEFAULT_RETURN = '/catalog';

/**
 * Only an in-app path may be a return target: one leading `/`, no `//host`, no backslash or
 * control characters (browsers strip tabs/newlines, turning `/\t/host` into `//host`).
 */
function safeReturnTo(path: string): string {
  if (!path.startsWith('/') || path.startsWith('//')) return DEFAULT_RETURN;
  // oxlint-disable-next-line no-control-regex -- control characters are exactly what we reject
  if (/[\\\u0000-\u001f\u007f]/.test(path)) return DEFAULT_RETURN;
  return path === '/' ? DEFAULT_RETURN : path;
}

/**
 * Shown instead of any page for a signed-out visitor. The only way in is the provider (OIDC or Google): the button
 * is a plain link to `/api/auth/login`, which redirects there and brings the visitor back to
 * `returnTo`. A failed login comes back as `/?loginError=<code>` (a fixed set of codes).
 */
export function LoginPage({ returnTo }: { returnTo: string }) {
  useSystemTheme();
  const [params] = useSearchParams();
  // No answer (yet, or failed) is treated as SSO: the button is the safe default.
  const methods = useAuthMethods();
  const google = methods.data?.google === true;
  const code = params.get('loginError');
  const href = `/api/auth/login?returnTo=${encodeURIComponent(safeReturnTo(returnTo))}`;
  return (
    <main className="flex min-h-svh items-center justify-center p-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>
            <h1 className="text-xl font-semibold">{strings.login.title}</h1>
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {code !== null && (
            <ErrorAlert
              title={strings.login.errorTitle}
              message={
                google && code === 'not_allowed'
                  ? strings.login.googleNotAllowed
                  : Object.hasOwn(strings.login.errors, code)
                    ? strings.login.errors[code]
                    : strings.login.errors.unknown
              }
            />
          )}
          {methods.isPending ? null : methods.data?.oidc === false ? (
            !methods.data.links ? (
              <p className="text-sm text-muted-foreground">{strings.login.linksDisabled}</p>
            ) : (
              <>
                <p className="text-sm text-muted-foreground">{strings.login.localHint}</p>
                <code className="rounded-md bg-muted px-3 py-2 font-mono text-sm">
                  {strings.login.localCommand}
                </code>
              </>
            )
          ) : (
            <>
              <p className="text-sm text-muted-foreground">
                {google ? strings.login.googleHint : strings.login.hint}
              </p>
              <a href={href} className={buttonVariants()}>
                {google ? strings.login.googleSubmit : strings.login.submit}
              </a>
            </>
          )}
        </CardContent>
      </Card>
    </main>
  );
}
