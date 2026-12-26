import { AccountFooter } from '@edition';
import { VersionResponse, type MeResponse } from '@mcp/contracts';
import { useQuery } from '@tanstack/react-query';
import { LogOutIcon } from 'lucide-react';
import { useState } from 'react';
import { api } from '@/api/client.ts';
import { ThemeSwitch } from '@/app/ThemeSwitch.tsx';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import {
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover';
import { initials } from '@/lib/initials.ts';
import { useHasUnsavedChanges } from '@/lib/unsavedChanges.ts';
import { strings } from '@/strings.ts';

/** The gateway version; nothing while loading or when the request fails. */
function VersionLine() {
  const version = useQuery({
    queryKey: ['version'],
    queryFn: () => api.get('/api/version', VersionResponse),
    retry: false,
    staleTime: Infinity,
  });
  if (!version.data) return null;
  return (
    <p className="text-[0.8125rem] wrap-anywhere text-muted-foreground">
      {strings.app.version(version.data.version)}
    </p>
  );
}

function SignOut() {
  const { logout } = useAuth();
  const [error, setError] = useState<unknown>(null);
  // An editor with unsaved changes: "Sign out" asks first, like leaving the page would.
  const unsaved = useHasUnsavedChanges();
  const [confirming, setConfirming] = useState(false);
  return (
    <>
      {error !== null && <ErrorAlert error={error} />}
      <Button
        variant="outline"
        className="w-full"
        onClick={() => {
          setError(null);
          if (unsaved) setConfirming(true);
          else logout().catch(setError);
        }}
      >
        <LogOutIcon aria-hidden />
        {strings.nav.logout}
      </Button>
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={strings.editor.leaveTitle}
        description={strings.editor.leaveDescription}
        confirmLabel={strings.nav.logout}
        destructive
        onConfirm={logout}
      />
    </>
  );
}

/** The circle with the initials and the panel under it. Not a menu: it holds a choice and texts. */
export function AccountMenu({ me }: { me: MeResponse }) {
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant="secondary"
            aria-label={strings.nav.account(me.name)}
            className="size-11 p-0 text-[0.8125rem] font-semibold md:size-9"
          />
        }
      >
        {initials(me.name)}
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={20}>
        <PopoverHeader>
          <PopoverTitle>{me.name}</PopoverTitle>
          <p className="text-[0.8125rem] text-muted-foreground">
            {me.role === 'admin' ? strings.nav.roleAdmin : strings.nav.roleMember}
          </p>
        </PopoverHeader>
        <div className="flex flex-col gap-1.5">
          <span aria-hidden className="font-medium">
            {strings.theme.label}
          </span>
          <ThemeSwitch />
        </div>
        <SignOut />
        <VersionLine />
        <AccountFooter />
      </PopoverContent>
    </Popover>
  );
}
