import type { ArtifactAccess, ArtifactView, PersonAccess } from '@mcp/contracts';
import { useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { useArtifactAccess } from '@/api/artifacts.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { formatDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';
import { reasonsText, whoText } from './accessText.ts';
import { artifactErrorText } from './errors.ts';
import { UnreachedWarnings } from './UnreachedWarnings.tsx';

const t = strings.artifactAccess;

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-x-3 sm:flex-row">
      <dt className="w-32 shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  );
}

function verdict(person: PersonAccess, folder: string): string {
  if (person.denied === 'suspended' && person.managed)
    return t.denied.suspendedManaged(person.name);
  if (person.denied !== null) return t.denied[person.denied](person.name, folder);
  return t.sees(person.name, reasonsText(person.reasons, t.reasons));
}

function baselineVerdict({ baseline }: PersonAccess): string {
  if (baseline === null) return t.notInBaseline;
  if (!baseline.gets) return t.getsNothing;
  const reasons = reasonsText(baseline.reasons, t.baselineReasons);
  return baseline.mode === 'required' ? t.getsRequired(reasons) : t.getsDefault(reasons);
}

/** How fresh the person's groups are; a service account's are kept here. */
function groupsNote(person: PersonAccess): string | undefined {
  if (person.managed) return t.managed;
  if (person.kind === 'service') return undefined;
  return person.lastLoginAt === null
    ? t.neverSignedIn
    : t.groupsAsOf(formatDateTime(person.lastLoginAt));
}

function PersonVerdict({ person, access }: { person: PersonAccess; access: ArtifactAccess }) {
  const note = groupsNote(person);
  return (
    <div role="status" className="flex flex-col gap-1">
      <p className="font-medium">{verdict(person, access.folder.name)}</p>
      {access.baseline !== null && <p>{baselineVerdict(person)}</p>}
      {note !== undefined && <p className="text-muted-foreground">{note}</p>}
    </div>
  );
}

function PersonCheck({ artifact }: { artifact: ArtifactView }) {
  const [user, setUser] = useState<string>();
  const access = useArtifactAccess(
    artifact.kind,
    artifact.slug,
    { user },
    { enabled: user !== undefined },
  );
  return (
    <div className="flex flex-col gap-2">
      <Field label={t.check} id="access-person" hint={t.checkHint}>
        {({ id, describedBy }) => (
          // One person at a time: the last one picked.
          <PeoplePicker
            id={id}
            describedBy={describedBy}
            value={user === undefined ? [] : [user]}
            onChange={(ids) => setUser(ids.at(-1))}
          />
        )}
      </Field>
      {user !== undefined && access.isError && (
        <ErrorAlert message={artifactErrorText(access.error)} />
      )}
      {access.data?.person !== undefined && (
        <PersonVerdict person={access.data.person} access={access.data} />
      )}
    </div>
  );
}

function Policy({ kind, access }: { kind: ArtifactView['kind']; access: ArtifactAccess }) {
  const { folder, baseline, people } = access;
  const { policy } = folder;
  return (
    <>
      <dl className="flex flex-col gap-1">
        <Row label={t.visibleTo}>{whoText(policy.visibility, people)}</Row>
        <Row label={t.publishers}>{whoText(policy.publishers, people, t.everyoneInFolder)}</Row>
        <Row label={t.review}>
          {policy.review === 'required' && policy.reviewers !== undefined
            ? t.reviewBy(whoText(policy.reviewers, people, t.everyoneInFolder))
            : t.reviewNone}
        </Row>
        {kind === 'skill' && (
          <Row label={t.baseline}>
            {baseline === null
              ? t.noBaseline
              : t.baselineOf(baseline.mode, whoText(baseline.access, people))}
          </Row>
        )}
      </dl>
      <p className="text-muted-foreground">
        {folder.ownPolicy ? t.fromPolicy(folder.name) : t.fromDefault(folder.name)} {t.admins}{' '}
        <Link
          to={`/admin/folders/${encodeURIComponent(folder.slug)}`}
          className="text-primary underline underline-offset-4"
        >
          {t.openPolicy}
        </Link>
      </p>
      {folder.status === 'archived' ? (
        <p>{t.folderArchived}</p>
      ) : (
        access.status === 'archived' && <p>{t.archived}</p>
      )}
      {!access.published && <p>{t.unpublished}</p>}
      {baseline !== null && (
        <UnreachedWarnings folder={folder.name} unreached={baseline.unreached} />
      )}
    </>
  );
}

function AdminPanel({ artifact }: { artifact: ArtifactView }) {
  const access = useArtifactAccess(artifact.kind, artifact.slug);
  return (
    <section
      aria-label={t.title}
      className="flex flex-col gap-3 rounded-xl border bg-card px-4 py-5 text-sm md:px-6"
    >
      <h2 className="font-medium">{t.title}</h2>
      {access.isError && <ErrorAlert message={artifactErrorText(access.error)} />}
      {access.isPending && <Skeleton className="h-20 w-full" />}
      {access.data !== undefined && (
        <>
          <Policy kind={artifact.kind} access={access.data} />
          <PersonCheck artifact={artifact} />
        </>
      )}
    </section>
  );
}

/** Who sees the artifact and why, for administrators; nobody else asks the server or sees anything. */
export function AccessPanel({ artifact }: { artifact: ArtifactView }) {
  const { me } = useAuth();
  return me?.role === 'admin' ? <AdminPanel artifact={artifact} /> : null;
}
