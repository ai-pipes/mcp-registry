import type { AccessInput, AdminTool } from '@mcp/contracts';
import { useState, type FormEvent, type RefObject } from 'react';
import { isAnswerLost } from '@/api/errors.ts';
import { AccessFieldset } from '@/admin/access/AccessFieldset.tsx';
import {
  accessErrorsOf,
  accessInputOf,
  accessValueOf,
  isNobody,
  type AccessErrors,
  type AccessValue,
} from '@/admin/access/accessModel.ts';
import { Bar } from '@/components/Bar.tsx';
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
import { useReturnFocus } from '@/lib/focus.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { groupsWithoutServer, rulesDiffer } from './toolRules.ts';

const t = strings.tools;

interface Props {
  tools: AdminTool[];
  open: boolean;
  /** Takes the focus at closing, when what opened the window is gone. */
  heir: RefObject<HTMLElement | null>;
  serverAccess: AccessInput;
  /** Gives the tools the rule; null removes theirs. */
  onSave: (access: AccessInput | null) => Promise<void>;
  onClose: () => void;
}

function AccessForm({ tools, serverAccess, onSave, onClose }: Omit<Props, 'open' | 'heir'>) {
  const mixed = rulesDiffer(tools);
  const [value, setValue] = useState<AccessValue>(() =>
    accessValueOf(mixed ? undefined : tools[0]?.access),
  );
  const [errors, setErrors] = useState<AccessErrors>({});
  const [saving, setSaving] = useState(false);
  const access = accessInputOf(value);
  const outside = groupsWithoutServer(access, serverAccess);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (isNobody(access)) {
      setErrors({ groups: strings.form.accessEmpty });
      return;
    }
    setErrors({});
    setSaving(true);
    try {
      await onSave(access.kind === 'all' ? null : access);
      onClose();
    } catch (error) {
      setErrors(accessErrorsOf(error));
      setSaving(false);
    }
  }

  return (
    <form className="flex flex-col gap-5" noValidate onSubmit={(e) => void submit(e)}>
      {errors.form !== undefined && (
        <ErrorAlert
          title={isAnswerLost(errors.form) ? t.maybeChanged : undefined}
          error={errors.form}
        />
      )}
      {mixed && (
        <div role="status">
          <Bar>{t.accessMixed}</Bar>
        </div>
      )}
      <AccessFieldset
        legend={t.accessLegend}
        allLabel={t.accessInherit}
        groupsLabel={t.accessSome}
        groupsHint={t.accessSomeHint}
        idPrefix="tool-access"
        value={value}
        onChange={setValue}
        errors={{ groups: errors.groups, users: errors.users }}
      />
      {outside.length > 0 && (
        <div role="status">
          <Bar>{t.accessOutside(outside.map(visibleText))}</Bar>
        </div>
      )}
      <p className="text-[0.8125rem] text-muted-foreground">{t.accessNote}</p>
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {strings.common.cancel}
        </Button>
        <Button type="submit" disabled={saving}>
          {saving ? strings.common.saving : strings.common.save}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Who may use the picked tools, among the people the server lets in. */
export function ToolAccessDialog({ open, heir, ...props }: Props) {
  const finalFocus = useReturnFocus(open, heir);
  return (
    <Dialog open={open} onOpenChange={(next) => !next && props.onClose()}>
      <DialogContent finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>{t.accessTitle(props.tools.length)}</DialogTitle>
          <DialogDescription>{t.accessHint}</DialogDescription>
        </DialogHeader>
        <AccessForm {...props} />
      </DialogContent>
    </Dialog>
  );
}
