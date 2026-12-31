import type { useReview } from '@/api/artifactMutations.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { artifactErrorText } from './errors.ts';

const t = strings.artifacts.pending;

/**
 * The question before an author takes back the version that waits. Keep it mounted: the button that
 * asks goes with the refresh, before the question has closed.
 */
export function WithdrawDialog({
  versionId,
  first,
  open,
  onOpenChange,
  finalFocus,
  review,
  onWithdrawn,
}: {
  /** The version that was on the screen when it was asked; null before that. */
  versionId: string | null;
  /** Nothing is published. */
  first: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  finalFocus: () => HTMLElement | boolean;
  review: ReturnType<typeof useReview>;
  onWithdrawn?: () => void;
}) {
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      finalFocus={finalFocus}
      title={t.withdrawTitle}
      description={first ? t.withdrawFirstHint : t.withdrawHint}
      confirmLabel={t.withdraw}
      destructive
      errorText={artifactErrorText}
      onConfirm={async () => {
        if (versionId === null) return;
        await review.mutateAsync({ action: 'reject', versionId });
        notify.success(t.withdrawn);
        onWithdrawn?.();
      }}
    />
  );
}
