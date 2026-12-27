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

const isUsable = ({ state }: Service) => state === 'ready' || state === 'shared';

function agentHint(services: Service[], problems: number | undefined): string {
  // With a problem in the gateway a service may be open and still not work.
  if (problems !== 0) return h.noAgentHint.unknown;
  if (services.length === 0 || services.some(({ state }) => state === 'unknown')) {
    return h.noAgentHint.unknown;
  }
  if (services.every(isUsable)) return h.noAgentHint.all;
  return services.some(isUsable) ? h.noAgentHint.some : h.noAgentHint.none;
}

/** What Home says first. `Home` alone where nothing can be claimed. */
export function HomeHeader({
  view,
  services,
  needs,
  problems,
  agents,
  admin,
  page,
  onConnectAgent,
  onGuide,
}: {
  view: View;
  /** What is known of each: empty where the view claims nothing about it. */
  services: Service[];
  needs: Need[];
  /** Of the gateway; undefined where that is not known. */
  problems: number | undefined;
  /** Those the server has seen. */
  agents: number;
  admin: boolean;
  /** Takes the focus of what goes from the header. */
  page: RefObject<HTMLElement | null>;
  onConnectAgent: () => void;
  /** Back to the guide the person has left. */
  onGuide: () => void;
}) {
  const usable = services.some(isUsable);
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
      return (
        <PageHeader
          title={agents === 0 ? h.noAgentYet : h.noCallsYet(agents)}
          description={h.guideLeft}
          actions={
            <HandOverButton heir={page} size="default" onClick={onGuide}>
              {h.goOn}
            </HandOverButton>
          }
        />
      );
    case 'noAgent':
      return (
        <PageHeader
          title={h.noAgent}
          description={agentHint(services, problems)}
          actions={
            <HandOverButton heir={page} size="default" onClick={onConnectAgent}>
              <PlusIcon aria-hidden />
              {strings.connectAgent.title}
            </HandOverButton>
          }
        />
      );
    case 'needs': {
      const has = (kind: Need['kind']) => needs.some((need) => need.kind === kind);
      let hint: string | undefined = has('signIn') ? h.restWorks : h.allWorks;
      if (!usable) hint = h.nothingToUse;
      // The problem may be of a service the person uses, so none is said to work.
      else if (has('gateway')) hint = needs.length === 1 ? h.nothingElse : undefined;
      return <PageHeader title={h.needs(view.count)} description={hint} />;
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
