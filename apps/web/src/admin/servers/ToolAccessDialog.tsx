import type { AccessInput, AdminTool } from '@mcp/contracts';
import { TriangleAlertIcon } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { isApiError } from '@/api/errors.ts';
import { AccessFieldset } from '@/admin/access/AccessFieldset.tsx';
import {
  accessFieldOf,
  accessInputOf,
  accessValueOf,
  type AccessValue,
} from '@/admin/access/accessModel.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { strings } from '@/strings.ts';
import { groupsWithoutServer, rulesDiffer } from './toolRules.ts';

const t = strings.tools;

interface Errors {
  groups?: string;
  users?: string;
  form?: unknown;
}

function errorsOf(error: unknown): Errors {
  if (!isApiError(error)) return { form: error };
  const sub = /^access\.(groups|users)(?:\.\d+)?: (.*)$/s.exec(error.message);
  if (sub) return sub[1] === 'users' ? { users: sub[2] ?? '' } : { groups: sub[2] ?? '' };
  const field = accessFieldOf(error.code, error.message);
  return field ? { [field]: error.message } : { form: error };
}

interface Props {
  tools: AdminTool[];
  serverAccess: AccessInput;
  /** Of an agent, where administrators are judged as everyone else. */
  agent?: boolean;
  /** Gives the tools the rule; null removes theirs. */
  onSave: (access: AccessInput | null) => Promise<void>;
  onClose: () => void;
}

function AccessForm({ tools, serverAccess, onSave, onClose }: Props) {
  const mixed = rulesDiffer(tools);
  const [value, setValue] = useState<AccessValue>(() =>
    accessValueOf(mixed ? undefined : tools[0]?.access),
  );
  const [errors, setErrors] = useState<Errors>({});
  const [saving, setSaving] = useState(false);
  const access = accessInputOf(value);
  const outside = groupsWithoutServer(access, serverAccess);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (access.kind === 'groups' && access.groups.length + (access.users?.length ?? 0) === 0) {
      setErrors({ groups: strings.form.accessEmpty });
      return;
    }
    setErrors({});
    setSaving(true);
    try {
      await onSave(access.kind === 'all' ? null : access);
      onClose();
    } catch (error) {
      setErrors(errorsOf(error));
      setSaving(false);
    }
  }

  return (
    <form className="flex flex-col gap-5" noValidate onSubmit={(e) => void submit(e)}>
      {errors.form !== undefined && <ErrorAlert error={errors.form} />}
      {mixed && (
        <p role="status" className="flex items-start gap-2 text-sm">
          <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
          {t.accessMixed}
        </p>
      )}
      <AccessFieldset
        legend={t.accessLegend}
        allLabel={t.accessInherit}
        idPrefix="tool-access"
        value={value}
        onChange={setValue}
        errors={{ groups: errors.groups, users: errors.users }}
      />
      {outside.length > 0 && (
        <p role="status" className="flex items-start gap-2 text-sm text-destructive">
          <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
          {t.accessOutside(outside)}
        </p>
      )}
      <DialogFooter>
        <Button type="submit" disabled={saving}>
          {saving ? strings.common.saving : strings.common.save}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Who may use the picked tools, among the people the server lets in. */
export function ToolAccessDialog(props: Props) {
  return (
    <Dialog open onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t.accessTitle(props.tools.length)}</DialogTitle>
          <DialogDescription>{props.agent ? t.accessHintAgent : t.accessHint}</DialogDescription>
        </DialogHeader>
        <AccessForm {...props} />
      </DialogContent>
    </Dialog>
  );
}
