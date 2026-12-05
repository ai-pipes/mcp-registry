import { useSearchParams } from 'react-router';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { buttonVariants } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { strings } from '@/strings.ts';

const t = strings.oauth;

/** `/consent/error?code=`: why the gateway could not start the authorization (fixed codes only). */
export function OAuthErrorPage() {
  const [params] = useSearchParams();
  const code = params.get('code') ?? '';
  const message = Object.hasOwn(t.errors, code) ? t.errors[code] : t.errors.unknown;
  return (
    <main className="flex min-h-svh items-center justify-center p-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>
            <h1 className="text-xl font-semibold">{t.errorTitle}</h1>
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <ErrorAlert title={t.errorTitle} message={message} />
          <a href="/" className={buttonVariants({ variant: 'outline' })}>
            {t.errorBack}
          </a>
        </CardContent>
      </Card>
    </main>
  );
}
