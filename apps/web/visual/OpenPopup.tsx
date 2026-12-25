import { ArchiveIcon, PencilIcon } from 'lucide-react';
import type { ReactElement } from 'react';
import { useParams } from 'react-router';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxItem,
  ComboboxList,
  useComboboxAnchor,
} from '@/components/ui/combobox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';

const ACCESS = [
  { value: 'any', label: 'Any access' },
  { value: 'everyone', label: 'Everyone' },
  { value: 'developers', label: 'developers' },
  { value: 'closed', label: 'Nobody yet (disabled)' },
];

function OpenSelect() {
  return (
    <Select items={ACCESS} defaultValue="any" open>
      {/* Wider than its longest choice, so the list takes the width of the field. */}
      <SelectTrigger aria-label="Access" className="w-64">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {ACCESS.map((a) => (
          <SelectItem key={a.value} value={a.value} disabled={a.value === 'closed'}>
            {a.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function OpenDropdownMenu() {
  return (
    <DropdownMenu open>
      <DropdownMenuTrigger render={<Button variant="outline" />}>Actions</DropdownMenuTrigger>
      <DropdownMenuContent>
        <DropdownMenuGroup>
          <DropdownMenuLabel>Skill</DropdownMenuLabel>
          <DropdownMenuItem>
            <PencilIcon />
            Edit
          </DropdownMenuItem>
          <DropdownMenuItem disabled>Move</DropdownMenuItem>
          <DropdownMenuCheckboxItem checked>Show hidden</DropdownMenuCheckboxItem>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive">
          <ArchiveIcon />
          Archive
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

const GROUPS = ['developers', 'analytics', 'local:ops'];

function OpenCombobox() {
  const anchor = useComboboxAnchor();
  return (
    <Combobox multiple items={GROUPS} defaultValue={['developers']} open>
      <ComboboxChips ref={anchor}>
        <ComboboxChip removeLabel="Remove developers">developers</ComboboxChip>
        <ComboboxChipsInput aria-label="Groups" />
      </ComboboxChips>
      <ComboboxContent anchor={anchor} initialFocus={false}>
        <ComboboxList>
          {(group: string) => (
            <ComboboxItem key={group} value={group}>
              {group}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}

function OpenTooltip() {
  return (
    <div className="pt-10">
      <Tooltip open>
        <TooltipTrigger render={<Button variant="outline" />}>gitea</TooltipTrigger>
        <TooltipContent>Request ID: req-7f3a</TooltipContent>
      </Tooltip>
    </div>
  );
}

function OpenDialog() {
  return (
    <Dialog open>
      <DialogContent initialFocus={false}>
        <DialogHeader>
          <DialogTitle>New token</DialogTitle>
          <DialogDescription>It is shown once. Keep it like a password.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="token-name">Name</Label>
          <Input id="token-name" defaultValue="laptop" />
        </div>
        <DialogFooter>
          <Button variant="outline">Cancel</Button>
          <Button>Create</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function OpenAlertDialog() {
  return (
    <AlertDialog open>
      <AlertDialogContent initialFocus={false}>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete the group?</AlertDialogTitle>
          <AlertDialogDescription>
            Its members lose the access the group gave them.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction variant="destructive">Delete</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

function OpenSheet() {
  return (
    <Sheet open>
      <SheetContent initialFocus={false}>
        <SheetHeader>
          <SheetTitle>Rules of General</SheetTitle>
          <SheetDescription>Everything in the folder follows these rules.</SheetDescription>
        </SheetHeader>
      </SheetContent>
    </Sheet>
  );
}

const POPUPS: Record<string, () => ReactElement> = {
  select: OpenSelect,
  'dropdown-menu': OpenDropdownMenu,
  combobox: OpenCombobox,
  tooltip: OpenTooltip,
  dialog: OpenDialog,
  'alert-dialog': OpenAlertDialog,
  sheet: OpenSheet,
};

/** One popup, open. The gallery frames it, so that a popup fixed to the window has its own one. */
export function OpenPopup() {
  const { name = '' } = useParams();
  const Popup = POPUPS[name];
  if (!Popup) throw new Error(`no popup example named ${name}`);
  return (
    <div className="p-4">
      <Popup />
    </div>
  );
}
