import type { ArtifactKind } from '@mcp/contracts';
import { TriangleAlertIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { compareUrl } from '@/artifacts/kinds.ts';
import { Button, buttonVariants } from '@/components/ui/button';
import { Card, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { strings } from '@/strings.ts';
import type { Conflict } from './saveOutcome.ts';

const t = strings.editor;

interface ConflictCardProps {
  kind: ArtifactKind;
  slug: string | undefined;
  conflict: Conflict;
  title: string;
  saving: boolean;
  onOverwrite: () => void;
  /** More actions after "Save over version N". */
  children?: ReactNode;
}

/** "Someone else published meanwhile": the changes in a new tab, and saving over them. */
export function ConflictCard({
  kind,
  slug,
  conflict,
  title,
  saving,
  onOverwrite,
  children,
}: ConflictCardProps) {
  return (
    <Card role="alert" className="border-destructive/50">
      <CardHeader className="gap-3">
        <CardTitle className="flex items-center gap-2">
          <TriangleAlertIcon aria-hidden className="size-4 text-destructive" />
          {title}
        </CardTitle>
        {conflict.missing.length > 0 && (
          <CardDescription className="text-destructive">
            {t.conflictMissing(conflict.latest, conflict.missing.join(', '))}
          </CardDescription>
        )}
        <div className="flex flex-wrap gap-2">
          {/* A new tab: the edits on this page stay as they are. */}
          {slug !== undefined && (
            <a
              className={buttonVariants({ variant: 'outline' })}
              href={compareUrl(kind, slug, conflict.base, conflict.latest)}
              target="_blank"
              rel="noopener noreferrer"
            >
              {t.viewChanges}
            </a>
          )}
          <Button disabled={saving} onClick={onOverwrite}>
            {t.overwrite(conflict.latest)}
          </Button>
          {children}
        </div>
      </CardHeader>
    </Card>
  );
}
