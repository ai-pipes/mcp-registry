import { useState, type ReactElement, type ReactNode } from 'react';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog';
import { strings } from '@/strings.ts';

export interface ConfirmDialogProps {
  /**
   * The element that opens the dialog, e.g. `<Button variant="outline">Archive</Button>`.
   * Omit it for a dialog opened by code (with `open`/`onOpenChange`); null while there is nothing
   * to confirm.
   */
  trigger?: ReactElement | null;
  title: string;
  description?: ReactNode;
  /** Under the description, e.g. a tick that the confirmation waits for (`disabled`). */
  children?: ReactNode;
  disabled?: boolean;
  /** Text of the confirming button. */
  confirmLabel: string;
  /** Red confirming button (irreversible or disruptive actions). */
  destructive?: boolean;
  /**
   * Runs on confirmation. The dialog stays open (button disabled) until it settles: closes when
   * it resolves, shows the error inside the dialog when it rejects.
   */
  onConfirm: () => Promise<unknown> | void;
  /** The text of a failed confirmation; `describeError` when omitted. */
  errorText?: (error: unknown) => string;
  /** Its title; the usual one when omitted or undefined. */
  errorTitle?: (error: unknown) => string | undefined;
  /** Controlled open state (e.g. a route blocker); uncontrolled when omitted. */
  open?: boolean;
  /** Called on every open/close, including the close after a successful confirmation. */
  onOpenChange?: (open: boolean) => void;
  /** Where the focus goes at closing; without it, back to what had it before. */
  finalFocus?: (() => HTMLElement | boolean) | undefined;
}

/** «Are you sure?» on top of the shadcn `alert-dialog`; shared by every confirm-first action. */
export function ConfirmDialog({
  trigger,
  title,
  description,
  children,
  disabled = false,
  confirmLabel,
  destructive = false,
  onConfirm,
  errorText,
  errorTitle,
  open: controlledOpen,
  onOpenChange: notifyOpenChange,
  finalFocus,
}: ConfirmDialogProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  const open = controlledOpen ?? uncontrolledOpen;
  function setOpen(next: boolean) {
    setUncontrolledOpen(next);
    notifyOpenChange?.(next);
  }
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);

  function onOpenChange(next: boolean) {
    if (pending) return; // no closing mid-request
    setOpen(next);
    // On closing too: a dialog that code opens does not come here before it is open.
    setError(null);
  }

  async function confirm() {
    setPending(true);
    setError(null);
    try {
      await onConfirm();
      setOpen(false);
    } catch (e) {
      setError(e);
    } finally {
      setPending(false);
    }
  }

  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      {trigger && <AlertDialogTrigger render={trigger} />}
      <AlertDialogContent finalFocus={finalFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          {description && <AlertDialogDescription>{description}</AlertDialogDescription>}
        </AlertDialogHeader>
        {children}
        {error !== null && (
          <ErrorAlert error={error} title={errorTitle?.(error)} message={errorText?.(error)} />
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>{strings.confirm.cancel}</AlertDialogCancel>
          <AlertDialogAction
            variant={destructive ? 'destructive' : 'default'}
            // It may go off under the press, and come back.
            disabled={pending || disabled}
            focusableWhenDisabled
            onClick={() => void confirm()}
          >
            {confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
