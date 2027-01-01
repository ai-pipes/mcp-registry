import type { ServerView } from '@mcp/contracts';
import { useState, type RefObject } from 'react';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { useSetStatus } from './serverActions.ts';
import { SettingsPart } from './SettingsPart.tsx';

const t = strings.servers.page;

/** Turns a server off after a question; it is turned on in the bar over the page. */
export function TurnOff({
  server: { slug, name, status },
  heir,
}: {
  server: ServerView;
  /** Takes the focus of the button, which goes with the part. */
  heir: RefObject<HTMLElement | null>;
}) {
  const { mutateAsync } = useSetStatus(slug);
  const [asking, setAsking] = useState(false);
  const finalFocus = useReturnFocus(asking, heir);
  return (
    <>
      {status === 'active' && (
        <SettingsPart title={t.turnOffTitle} hint={t.turnOffHint}>
          <HandOverButton
            heir={heir}
            size="default"
            variant="outline"
            className="self-start text-destructive"
            onClick={() => setAsking(true)}
          >
            {t.turnOff}
          </HandOverButton>
        </SettingsPart>
      )}
      {/* Outside the part, which goes with the refresh before the question has closed. */}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={visibleText(t.turnOffQuestion(name))}
        description={t.turnOffDescription}
        confirmLabel={t.turnOff}
        destructive
        finalFocus={finalFocus}
        onConfirm={() => mutateAsync('disabled')}
      />
    </>
  );
}
