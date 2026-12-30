import type { ArtifactAccess, ArtifactView } from '@mcp/contracts';
import { useRef, useState, type ReactNode, type RefObject } from 'react';
import { GiveOutSheet } from '@/admin/teamSkills/GiveOutSheet.tsx';
import { useBaselines } from '@/api/artifacts.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { ListAlert } from '@/components/ListAlert.tsx';
import { Panel } from '@/components/Panel.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { keptFromAll } from './accessText.ts';
import { artifactErrorText } from './errors.ts';
import { Who } from './RuleRows.tsx';
import { UnreachedWarnings } from './UnreachedWarnings.tsx';

const t = strings.artifactAccess.given;

/** Who gets a skill without asking, and the way to change that. */
export function GivenOut({
  artifact,
  access,
  known,
  heir,
}: {
  artifact: ArtifactView;
  access: ArtifactAccess;
  /** The access is not out of date. */
  known: boolean;
  /** Takes the focus when the panel goes. */
  heir: RefObject<HTMLElement | null>;
}): ReactNode {
  const panel = useRef<HTMLElement>(null);
  const { baseline, folder, people } = access;
  const denied = (text: string) => (known ? text : strings.artifactAccess.before(text));
  const kept = keptFromAll(access);
  const given = useLoaded(useBaselines({ enabled: kept === undefined }));
  // `n` counts the openings: each begins anew.
  const [sheet, setSheet] = useState({ n: 0, open: false });
  let body: ReactNode;
  if (baseline) {
    const { mode } = baseline;
    body = (
      <>
        <div className="font-medium wrap-anywhere">
          <Who access={baseline.access} people={people} everyone={t.everyone} />
        </div>
        <p className="text-[0.8125rem] text-muted-foreground">
          {kept ? `${denied(t.keptFromAll[kept])} ${t[`${mode}Then`]}` : t[mode]}
        </p>
        <UnreachedWarnings folder={folder.name} unreached={baseline.unreached} />
      </>
    );
  } else {
    body = (
      <p className="text-muted-foreground">
        {denied(t.nobody)}
        {known && !kept && ` ${t.addThemselves}`}
      </p>
    );
  }
  return (
    <Panel
      title={t.title}
      ref={panel}
      heir={heir}
      action={
        !kept && (
          <HandOverButton
            heir={panel}
            variant="outline"
            // Without the list the settings to begin with are not known.
            disabled={given.data === undefined}
            focusableWhenDisabled
            onClick={() => setSheet(({ n }) => ({ n: n + 1, open: true }))}
          >
            {baseline ? t.change : t.give}
          </HandOverButton>
        )
      }
    >
      <div className="flex flex-col gap-3 border-t px-4 py-5 md:px-6">
        {!kept && given.failure && given.data === undefined && (
          <ListAlert
            title={t.failed}
            message={artifactErrorText(given.failure)}
            {...given.retry}
            results={panel}
          />
        )}
        {body}
      </div>
      <GiveOutSheet
        key={sheet.n}
        skill={artifact.slug}
        given={given}
        open={sheet.open}
        heir={panel}
        onClose={() => setSheet((s) => ({ ...s, open: false }))}
      />
    </Panel>
  );
}
