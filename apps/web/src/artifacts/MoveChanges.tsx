import type { ArtifactAccess, ArtifactView, FolderView } from '@mcp/contracts';
import { useArtifactAccess } from '@/api/artifacts.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Checkbox } from '@/components/ui/checkbox';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { strings } from '@/strings.ts';
import { addedTo, whoText } from './accessText.ts';
import { artifactErrorText } from './errors.ts';
import { UnreachedWarnings } from './UnreachedWarnings.tsx';
import { Warning } from './Warning.tsx';

const t = strings.artifactAccess;

/**
 * Whether the move shows the artifact to everyone when only some see it now. A source the server
 * says nothing about counts as restricted, so the question is asked rather than skipped.
 */
export const opensToEveryone = (from: FolderView | undefined, to: FolderView): boolean =>
  to.audience === 'everyone' && from?.audience !== 'everyone';

type Change = [label: string, now: string, after: string];

const audienceText = (f: FolderView | undefined) =>
  f?.audience === 'everyone' ? t.everyone : t.restricted;
const reviewText = (review: FolderView['review'] | undefined) =>
  review === 'required' ? t.reviewRequired : t.reviewNone;

function Changes({ rows }: { rows: Change[] }) {
  return (
    <Table aria-label={t.move.change}>
      <TableHeader>
        <TableRow>
          <TableHead />
          <TableHead>{t.move.now}</TableHead>
          <TableHead>{t.move.after}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map(([label, now, after]) => (
          <TableRow key={label}>
            <TableHead scope="row">{label}</TableHead>
            <TableCell className="whitespace-normal">{now}</TableCell>
            <TableCell
              className={now === after ? 'whitespace-normal' : 'font-medium whitespace-normal'}
            >
              {after}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

const visible = (a: ArtifactAccess) => whoText(a.folder.policy.visibility, a.people);
const publish = (a: ArtifactAccess) =>
  whoText(a.folder.policy.publishers, a.people, t.everyoneInFolder);

function AdminChanges({ now, after }: { now: ArtifactAccess; after: ArtifactAccess }) {
  const added = addedTo(now.folder.policy.visibility, after.folder.policy.visibility);
  return (
    <>
      <Changes
        rows={[
          [t.visibleTo, visible(now), visible(after)],
          [t.publishers, publish(now), publish(after)],
          [t.review, reviewText(now.folder.policy.review), reviewText(after.folder.policy.review)],
        ]}
      />
      {added !== undefined && <Warning>{t.move.widens(whoText(added, after.people))}</Warning>}
      {after.baseline !== null && (
        <UnreachedWarnings folder={after.folder.name} unreached={after.baseline.unreached} />
      )}
    </>
  );
}

/** An administrator's rows name the groups and people; the server judges both folders. */
function AdminPreview({ artifact, to }: { artifact: ArtifactView; to: FolderView }) {
  const now = useArtifactAccess(artifact.kind, artifact.slug);
  const after = useArtifactAccess(artifact.kind, artifact.slug, { folder: to.slug });
  const error = now.error ?? after.error;
  if (error !== null) return <ErrorAlert message={artifactErrorText(error)} />;
  if (now.data === undefined || after.data === undefined) {
    return <Skeleton className="h-28 w-full" />;
  }
  return <AdminChanges now={now.data} after={after.data} />;
}

interface MoveChangesProps {
  artifact: ArtifactView;
  from: FolderView | undefined;
  to: FolderView;
  isAdmin: boolean;
  /** The person confirmed that everyone will see it. */
  confirmed: boolean;
  onConfirmed: (confirmed: boolean) => void;
}

/**
 * What the move changes: who sees it, who publishes, the review. Somebody who is not an
 * administrator learns only whether a folder is open to everyone, never who sees it.
 */
export function MoveChanges({
  artifact,
  from,
  to,
  isAdmin,
  confirmed,
  onConfirmed,
}: MoveChangesProps) {
  const { kind, folder } = artifact;
  return (
    <div className="flex flex-col gap-3">
      {isAdmin ? (
        <AdminPreview artifact={artifact} to={to} />
      ) : (
        <>
          <Changes
            rows={[
              [t.visibleTo, audienceText(from), audienceText(to)],
              [t.review, reviewText(from?.review), reviewText(to.review)],
            ]}
          />
          {from?.audience === 'restricted' && to.audience === 'restricted' && (
            <p className="text-sm text-muted-foreground">{t.move.otherAudience}</p>
          )}
        </>
      )}
      <ul className="list-disc pl-5 text-sm text-muted-foreground">
        {kind === 'skill' && <li>{t.move.subscribers(folder.name, to.name)}</li>}
        <li>{t.move.installed}</li>
      </ul>
      {opensToEveryone(from, to) && (
        <Alert variant="destructive">
          <AlertTitle>{t.move.opensTitle}</AlertTitle>
          <AlertDescription className="flex flex-col gap-3">
            {t.move.opens(kind, folder.name, to.name)}
            <Label className="font-normal text-foreground">
              <Checkbox checked={confirmed} onCheckedChange={(c) => onConfirmed(c)} />
              {t.move.confirm(kind)}
            </Label>
          </AlertDescription>
        </Alert>
      )}
    </div>
  );
}
