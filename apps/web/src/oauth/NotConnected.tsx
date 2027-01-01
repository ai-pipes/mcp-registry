import type { ReactNode } from 'react';
import { SoloActions, SoloPage } from '@/components/SoloPage.tsx';
import { buttonVariants } from '@/components/ui/button';
import { strings } from '@/strings.ts';

/** The whole card about why an agent cannot be let in, with the way to the gateway. */
export function NotConnected({
  title,
  text,
  action,
}: {
  title: string;
  text: string;
  /** What to do first, before leaving. */
  action?: ReactNode;
}) {
  return (
    <SoloPage title={title} notice={<p>{text}</p>}>
      <SoloActions>
        {action}
        <a href="/" className={buttonVariants({ variant: action ? 'outline' : 'default' })}>
          {strings.oauth.openGateway}
        </a>
      </SoloActions>
    </SoloPage>
  );
}
