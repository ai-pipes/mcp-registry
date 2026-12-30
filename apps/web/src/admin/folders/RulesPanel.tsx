import type { FolderView } from '@mcp/contracts';
import { useRef, type RefObject } from 'react';
import { useUsers } from '@/api/queries.ts';
import { RuleRows } from '@/artifacts/RuleRows.tsx';
import { Bar } from '@/components/Bar.tsx';
import { Panel } from '@/components/Panel.tsx';
import { Button } from '@/components/ui/button';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { RemoveRules } from './RemoveRules.tsx';

const t = strings.folderRules;

/** The rules of a folder in words, and the ways to change them. */
export function RulesPanel({
  folder,
  known,
  waiting,
  onChange,
  heir,
}: {
  folder: FolderView;
  /** The folder is not out of date. */
  known: boolean;
  /** How many versions wait for review in it; undefined: not known. */
  waiting: number | undefined;
  onChange: () => void;
  /** Takes the focus when the panel goes. */
  heir: RefObject<HTMLElement | null>;
}) {
  const panel = useRef<HTMLElement>(null);
  const people = useLoaded(useUsers());
  const { policy, status } = folder;
  const openPublishers = policy?.visibility.kind === 'groups' && policy.publishers.kind === 'all';
  return (
    <Panel
      title={t.title}
      ref={panel}
      heir={heir}
      action={
        <Button variant="outline" size="sm" onClick={onChange}>
          {t.change}
        </Button>
      }
    >
      {policy && (
        <RuleRows
          of="folder"
          policy={policy}
          people={people.data}
          known={known}
          archived={status === 'archived'}
          moveSaid={openPublishers}
        />
      )}
      {openPublishers && (
        <div className="px-4 pb-5 md:px-6">
          <Bar>{status === 'archived' ? t.openPublishersArchived : t.openPublishers}</Bar>
        </div>
      )}
      <div className="flex min-h-14 flex-wrap items-center justify-between gap-x-3.5 gap-y-2 border-t px-4 py-3 md:px-6">
        <p className="min-w-0 flex-[1_1_12rem] text-[0.8125rem] text-muted-foreground">
          {t.admins}
        </p>
        <RemoveRules folder={folder} known={known} waiting={waiting} heir={panel} />
      </div>
    </Panel>
  );
}
