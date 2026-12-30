import { RefreshCwIcon, TriangleAlertIcon } from 'lucide-react';
import { Fragment, useId, type ReactNode } from 'react';
import { isApiError } from '@/api/errors.ts';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

/**
 * Russian text for a failed call. The client's own codes carry Russian messages; so do the
 * server's catalog-sync errors; other server messages are English, so they are replaced by the
 * generic HTTP text, unless the code has its own text (`strings.errors.codes`). Callers that know
 * a code pass their own `message`.
 */
const RUSSIAN_SERVER_CODES = new Set(['needs_connection', 'sync_failed']);

export function describeError(error: unknown): string {
  if (!isApiError(error)) return strings.errors.unknown;
  const known = strings.errors.codes[error.code];
  if (known !== undefined) return known;
  if (
    error.code === 'network_error' ||
    error.code === 'bad_response' ||
    RUSSIAN_SERVER_CODES.has(error.code)
  ) {
    return error.message;
  }
  return strings.errors.http(error.status);
}

export interface ErrorAlertProps {
  /** The failure; its text comes from `describeError` unless `message` is given. */
  error?: unknown;
  message?: ReactNode;
  title?: string | undefined;
  /** Adds a "Try again" button. */
  onRetry?: () => void;
  /** An attempt is running: the button is off until it ends. */
  retrying?: boolean;
  /**
   * How many attempts have failed. With each one more the text is put in anew: a screen reader
   * says nothing about a failure that leaves the alert as it was.
   */
  failures?: number;
  className?: string;
}

/** Page-level error (form errors go under the field, success into a toast). */
export function ErrorAlert({
  error,
  message,
  title,
  onRetry,
  retrying = false,
  failures,
  className,
}: ErrorAlertProps) {
  const titleId = useId();
  return (
    <Alert
      variant="destructive"
      className={cn(onRetry && 'md:has-[>svg]:grid-cols-[auto_1fr_auto]', className)}
    >
      <TriangleAlertIcon aria-hidden />
      {/* Not the whole alert: its button may have the focus. */}
      <Fragment key={failures}>
        <AlertTitle id={titleId}>{title ?? strings.errors.title}</AlertTitle>
        <AlertDescription>{message ?? describeError(error)}</AlertDescription>
      </Fragment>
      {onRetry && (
        <Button
          variant="outline"
          size="sm"
          // Beside the text; on a phone under it.
          className="col-start-2 mt-2 justify-self-start md:col-start-3 md:row-span-2 md:row-start-1 md:mt-0 md:self-center"
          // A page may have several of these buttons.
          aria-describedby={titleId}
          disabled={retrying}
          focusableWhenDisabled
          onClick={onRetry}
        >
          <RefreshCwIcon aria-hidden />
          {strings.common.tryAgain}
        </Button>
      )}
    </Alert>
  );
}
