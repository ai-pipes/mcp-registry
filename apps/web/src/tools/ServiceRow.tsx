import type { CatalogTool } from '@mcp/contracts';
import { ChevronDownIcon } from 'lucide-react';
import { useId, useRef, useState, type ComponentProps, type RefObject } from 'react';
import { ListPager, type ListPagerProps } from '@/components/ListPager.tsx';
import { Monogram } from '@/components/Monogram.tsx';
import { StatusLabel, type StatusLabelProps } from '@/components/StatusLabel.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useHandOverFocus } from '@/lib/focus.ts';
import { paginate } from '@/lib/listState.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import {
  toolKind,
  type Found,
  type Service,
  type ServiceState,
  type ToolKind,
} from './services.ts';

const t = strings.catalog;
const c = strings.connections;

/** Services on the page and tools of a service at a time. */
export const PAGE = 10;

type Heir = RefObject<HTMLElement | null>;

const STATES: Record<Exclude<ServiceState, 'unknown'>, StatusLabelProps['tone']> = {
  ready: 'success',
  expired: 'warning',
  missing: 'muted',
  shared: 'success',
};

const KINDS: Record<ToolKind, ComponentProps<typeof Badge>['variant']> = {
  reads: 'outline',
  changes: 'warning',
  deletes: 'destructive',
};

/** A small button that may go with a change of the service: `heir` takes its focus then. */
function RowButton({ heir, ...props }: ComponentProps<typeof Button> & { heir: Heir }) {
  const button = useRef<HTMLButtonElement>(null);
  useHandOverFocus(button, heir);
  return <Button ref={button} size="sm" {...props} />;
}

function signInTexts({ name, state, authKind }: Service) {
  if (state === 'missing') return { label: c.connect, aria: c.connectAria(name) };
  if (state === 'ready' && authKind === 'pat_user') {
    return { label: c.dialog.replace, aria: c.dialog.replaceTitle(name) };
  }
  return { label: t.signInAgain, aria: t.signInAgainAria(name) };
}

function ToolItem({ tool }: { tool: CatalogTool }) {
  const kind = toolKind(tool);
  return (
    <li className="flex flex-wrap items-center gap-x-3.5 gap-y-2 border-t px-4 py-3.5 md:px-6">
      <div className="min-w-0 flex-[1_1_240px]">
        <code className="text-[0.8125rem] font-semibold wrap-anywhere">
          <VisibleText text={tool.ref} />
        </code>
        {tool.description && (
          <p className="text-[0.8125rem] wrap-anywhere text-muted-foreground">
            <VisibleText text={tool.description} />
          </p>
        )}
      </div>
      <Badge variant={KINDS[kind]}>{t.kinds[kind]}</Badge>
    </li>
  );
}

/** The pages of a long list of tools. They go when a refresh leaves one page: `heir` has the focus. */
function ToolPages({ heir, ...pager }: ListPagerProps & { heir: Heir }) {
  const root = useRef<HTMLDivElement>(null);
  useHandOverFocus(root, heir);
  return (
    <div ref={root} className="border-t px-4 py-3 md:px-6">
      <ListPager {...pager} />
    </div>
  );
}

/** The tools under a service, a page at a time; another search starts from the first one. */
function ToolList({
  id,
  name,
  tools,
  q,
  heir,
}: {
  id: string;
  name: string;
  tools: CatalogTool[];
  q: string;
  heir: Heir;
}) {
  const [at, setAt] = useState({ q, page: 1 });
  const { rows, ...paged } = paginate(tools, at.q === q ? at.page : 1, PAGE);
  return (
    <div id={id}>
      <ul>
        {rows.map((tool) => (
          <ToolItem key={tool.ref} tool={tool} />
        ))}
      </ul>
      {paged.pages > 1 && (
        <ToolPages
          {...paged}
          heir={heir}
          noun={t.toolNoun}
          label={t.toolPages(name)}
          onPage={(page) => setAt({ q, page })}
        />
      )}
    </div>
  );
}

export interface ServiceRowProps extends Found {
  /** The search, trimmed. Opening or closing the tools by hand holds until it changes. */
  q: string;
  /** Takes the focus of what goes from the page. */
  heir: Heir;
  onSignIn: (service: Service) => void;
  onDisconnect: (service: Service) => void;
}

/** A service: what it is, how the person is signed in to it, and its tools under their number. */
export function ServiceRow({
  service,
  tools,
  matched,
  q,
  heir,
  onSignIn,
  onDisconnect,
}: ServiceRowProps) {
  const { slug, name, description, state } = service;
  const id = useId();
  const root = useRef<HTMLElement>(null);
  useHandOverFocus(root, heir);
  const [choice, setChoice] = useState({ q: '', open: false });
  const open = choice.q === q ? choice.open : matched;

  const total = service.tools?.length ?? 0;
  const count = tools && tools.length < total ? t.toolsFound(tools.length, total) : t.tools(total);
  const signIn = signInTexts(service);
  return (
    <article
      ref={root}
      aria-labelledby={`${id}-name`}
      className="overflow-hidden rounded-xl border bg-card"
    >
      <div className="flex flex-wrap items-center gap-x-3.5 gap-y-3 px-4 py-3.5 md:px-6">
        <div className="flex min-w-0 flex-[1_1_260px] items-center gap-3.5">
          <Monogram name={name} />
          <div className="min-w-0 wrap-anywhere">
            <div className="flex flex-wrap items-baseline gap-x-2">
              <h2
                id={`${id}-name`}
                className="text-lg leading-[1.3] font-semibold tracking-[-0.02em]"
              >
                {name}
              </h2>
              <code className="text-[0.8125rem] text-muted-foreground">{slug}</code>
            </div>
            {description && <p className="text-[0.8125rem] text-muted-foreground">{description}</p>}
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-x-3.5 gap-y-2">
          {state !== 'unknown' && <StatusLabel tone={STATES[state]}>{t.states[state]}</StatusLabel>}
          {service.authKind && (
            <RowButton
              heir={heir}
              variant={state === 'ready' ? 'outline' : 'default'}
              aria-label={signIn.aria}
              onClick={() => onSignIn(service)}
            >
              {signIn.label}
            </RowButton>
          )}
          {(state === 'ready' || state === 'expired') && (
            <RowButton
              heir={heir}
              variant="ghost"
              aria-label={c.disconnectAria(name)}
              onClick={() => onDisconnect(service)}
            >
              {c.disconnect}
            </RowButton>
          )}
          {total > 0 && (
            <RowButton
              heir={heir}
              variant="ghost"
              aria-label={t.toolsAria(count, name)}
              aria-expanded={open}
              aria-controls={open ? `${id}-tools` : undefined}
              onClick={() => setChoice({ q, open: !open })}
            >
              {count}
              <ChevronDownIcon aria-hidden className={cn(open && 'rotate-180')} />
            </RowButton>
          )}
          {service.tools && total === 0 && (
            <span className="text-[0.8125rem] text-muted-foreground">{t.noTools}</span>
          )}
        </div>
      </div>
      {open && tools && total > 0 && (
        <ToolList id={`${id}-tools`} name={name} tools={tools} q={q} heir={heir} />
      )}
    </article>
  );
}
