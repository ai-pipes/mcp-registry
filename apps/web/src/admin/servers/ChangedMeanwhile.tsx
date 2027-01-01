import type { ReactNode, RefObject } from 'react';
import { Bar } from '@/components/Bar.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { strings } from '@/strings.ts';

const t = strings.servers.page.changed;

/** Somebody else changed what is edited here: nothing is saved until the person chooses. */
export function ChangedMeanwhile({
  children,
  onOverwrite,
  onDrop,
  heir,
}: {
  /** What differs. */
  children: ReactNode;
  onOverwrite: () => void;
  onDrop: () => void;
  /** Takes the focus of the buttons, which go with the bar. */
  heir: RefObject<HTMLElement | null>;
}) {
  return (
    <div role="alert">
      <Bar
        title={t.title}
        actions={
          <>
            <HandOverButton heir={heir} variant="outline" onClick={onOverwrite}>
              {t.overwrite}
            </HandOverButton>
            <HandOverButton heir={heir} variant="outline" onClick={onDrop}>
              {t.drop}
            </HandOverButton>
          </>
        }
      >
        {children}
      </Bar>
    </div>
  );
}
