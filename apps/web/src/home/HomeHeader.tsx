import { PlusIcon } from 'lucide-react';
import type { RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { buttonVariants } from '@/components/ui/button';
import { strings } from '@/strings.ts';
import type { Service } from '@/tools/services.ts';
import type { Need, View } from './overview.ts';

const t = strings.home;
const h = t.headings;

/** What Home says first. `Home` alone where nothing can be claimed. */
export function HomeHeader({
  view,
  services,
  needs,
  hasAgent,
  admin,
  page,
  onConnectAgent,
}: {
  view: View;
  /** What is known of each: empty where the view claims nothing about it. */
  services: Service[];
  needs: Need[];
  hasAgent: boolean;
  admin: boolean;
  /** Takes the focus of what goes from the header. */
  page: RefObject<HTMLElement | null>;
  onConnectAgent: () => void;
}) {
  const usable = services.some(({ state }) => state === 'ready' || state === 'shared');
  switch (view.kind) {
    case 'noServices':
      if (!admin) return <PageHeader title={h.noServices} description={h.noServicesHint} />;
      return (
        <PageHeader
          title={h.addServer}
          description={h.addServerHint}
          actions={
            <HandOverLink heir={page} to="/admin/servers/new" className={buttonVariants()}>
              <PlusIcon aria-hidden />
              {h.addServer}
            </HandOverLink>
          }
        />
      );
    case 'guide':
    case 'noAgent':
      if (hasAgent) return <PageHeader title={t.title} />;
      return (
        <PageHeader
          title={h.noAgent}
          description={h.noAgentHint}
          actions={
            <HandOverButton heir={page} size="default" onClick={onConnectAgent}>
              <PlusIcon aria-hidden />
              {strings.connectAgent.title}
            </HandOverButton>
          }
        />
      );
    case 'needs': {
      const broken = needs.some(({ kind }) => kind !== 'review');
      const rest = broken ? h.restWorks : h.allWorks;
      return (
        <PageHeader title={h.needs(view.count)} description={usable ? rest : h.nothingToUse} />
      );
    }
    case 'calm':
      return usable ? (
        <PageHeader title={h.calm} description={h.calmHint} />
      ) : (
        <PageHeader title={h.notConnected} description={h.notConnectedHint} />
      );
    case 'loading':
    case 'unknown':
    default:
      return <PageHeader title={t.title} />;
  }
}
