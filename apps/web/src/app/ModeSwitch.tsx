import { useNavigate } from 'react-router';
import { MODE_HOME, type Mode } from '@/app/sections.ts';
import { segment, segmentedList } from '@/app/segmented.ts';
import { strings } from '@/strings.ts';

const MODES: readonly Mode[] = ['work', 'manage'];

/** For administrators only. The mode follows from the address, so a choice is a move to another page. */
export function ModeSwitch({
  mode,
  onNavigate,
  className,
}: {
  mode: Mode;
  onNavigate?: () => void;
  className?: string;
}) {
  const navigate = useNavigate();
  return (
    <div role="group" aria-label={strings.nav.mode} className={className}>
      <div className={segmentedList}>
        {MODES.map((m) => (
          <button
            key={m}
            type="button"
            aria-pressed={m === mode}
            className={segment}
            onClick={() => {
              onNavigate?.();
              void navigate(MODE_HOME[m]);
            }}
          >
            {strings.nav.modes[m]}
          </button>
        ))}
      </div>
    </div>
  );
}
