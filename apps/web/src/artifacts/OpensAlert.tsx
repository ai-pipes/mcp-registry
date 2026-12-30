import { TriangleAlertIcon } from 'lucide-react';
import { useRef, type RefObject } from 'react';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Checkbox } from '@/components/ui/checkbox';
import { Label } from '@/components/ui/label';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useHandOverFocus } from '@/lib/focus.ts';

/** That everyone will see what only some see now, and the tick without which it is not done. */
export function OpensAlert({
  title,
  text,
  label,
  confirmed,
  onConfirmed,
  heir,
}: {
  title: string;
  text: string;
  /** Of the tick. */
  label: string;
  confirmed: boolean;
  onConfirmed: (confirmed: boolean) => void;
  /** Takes the focus of the tick when a refresh takes the question away. */
  heir: RefObject<HTMLElement | null>;
}) {
  const root = useRef<HTMLDivElement>(null);
  useHandOverFocus(root, heir);
  return (
    <div ref={root}>
      <Alert variant="destructive">
        <TriangleAlertIcon aria-hidden />
        <AlertTitle>{title}</AlertTitle>
        <AlertDescription className="flex flex-col gap-3 wrap-anywhere">
          <div>
            <VisibleText text={text} />
          </div>
          <Label className="items-start font-normal text-foreground">
            <Checkbox checked={confirmed} onCheckedChange={(c) => onConfirmed(c)} />
            {label}
          </Label>
        </AlertDescription>
      </Alert>
    </div>
  );
}
