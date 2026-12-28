import {
  CheckIcon,
  CircleAlertIcon,
  InfoIcon,
  PlusIcon,
  SearchIcon,
  ServerIcon,
  XIcon,
} from 'lucide-react';
import type { ReactNode } from 'react';
import { FilterCombobox } from '@/admin/log/FilterCombobox.tsx';
import { LogPager } from '@/admin/log/LogPager.tsx';
import type { TimeChoice } from '@/admin/log/logTime.ts';
import { TimeFilter } from '@/admin/log/TimeFilter.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { ListFilters } from '@/components/ListFilters.tsx';
import { ListPager } from '@/components/ListPager.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxInput,
} from '@/components/ui/combobox';
import { Input } from '@/components/ui/input';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Select, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Separator } from '@/components/ui/separator';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { paginate } from '@/lib/listState.ts';
import { AccountPanels } from './AccountPanels.tsx';

const VARIANTS = ['default', 'outline', 'secondary', 'ghost', 'destructive', 'link'] as const;
const SIZES = ['xs', 'sm', 'default', 'lg'] as const;
const ICON_SIZES = ['icon-xs', 'icon-sm', 'icon', 'icon-lg'] as const;
const BADGES = [
  'default',
  'secondary',
  'outline',
  'success',
  'warning',
  'destructive',
  'brand',
  'ghost',
  'link',
] as const;
const ACCESS = [{ value: 'any', label: 'Any access' }];

/** The states of a control, as props: `data-show-focus` is explained in visual.css. */
const STATES: { name: string; props: Record<string, true> }[] = [
  { name: 'Normal', props: {} },
  { name: 'Focus', props: { 'data-show-focus': true } },
  { name: 'Error', props: { 'aria-invalid': true } },
  { name: 'Disabled', props: { disabled: true } },
];

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-3">
      <h2 className="text-lg font-semibold">{title}</h2>
      {children}
    </section>
  );
}

function Row({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap items-center gap-3">{children}</div>;
}

/** A control in every state, each under its name. */
function States({
  children,
}: {
  children: (props: Record<string, true>, id: string) => ReactNode;
}) {
  return (
    <div className="grid grid-cols-4 items-start gap-4 max-md:grid-cols-1">
      {STATES.map(({ name, props }) => (
        <div key={name} className="min-w-0 space-y-1.5">
          <div className="text-xs text-muted-foreground">{name}</div>
          {children(props, name)}
        </div>
      ))}
    </div>
  );
}

/** An open popup in a window of its own (OpenPopup.tsx). */
function Open({ name, className }: { name: string; className: string }) {
  return (
    <iframe
      title={`${name}, open`}
      src={`/gallery/open/${name}`}
      className={`block w-full rounded-md border ${className}`}
    />
  );
}

function Buttons() {
  return (
    <Section title="Button">
      <Row>
        {VARIANTS.map((variant) => (
          <Button key={variant} variant={variant}>
            {variant}
          </Button>
        ))}
      </Row>
      <Row>
        {VARIANTS.map((variant) => (
          <Button key={variant} variant={variant} data-show-focus>
            {variant}
          </Button>
        ))}
      </Row>
      <Row>
        {VARIANTS.map((variant) => (
          <Button key={variant} variant={variant} disabled>
            {variant}
          </Button>
        ))}
      </Row>
      <Row>
        {SIZES.map((size) => (
          <Button key={size} size={size}>
            <PlusIcon data-icon="inline-start" />
            {size}
          </Button>
        ))}
        {ICON_SIZES.map((size) => (
          <Button key={size} size={size} variant="outline" aria-label={size}>
            <PlusIcon />
          </Button>
        ))}
        <Button variant="outline" aria-invalid>
          Error
        </Button>
      </Row>
    </Section>
  );
}

function Fields() {
  return (
    <>
      <Section title="Label">
        <Row>
          <Label>Normal</Label>
          <div className="group" data-disabled="true">
            <Label>Disabled</Label>
          </div>
        </Row>
      </Section>
      <Section title="Input">
        <States>{(p) => <Input aria-label="Name" defaultValue="GitLab" {...p} />}</States>
        <Input aria-label="Empty" placeholder="Find a server" />
      </Section>
      <Section title="Textarea">
        <States>
          {(p) => <Textarea aria-label="Description" defaultValue="Git hosting" {...p} />}
        </States>
      </Section>
      <Section title="Input group">
        <States>
          {({ 'data-show-focus': focus, ...p }) => (
            <InputGroup data-show-focus={focus}>
              <InputGroupAddon>
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput aria-label="Search" placeholder="Search" {...p} />
            </InputGroup>
          )}
        </States>
      </Section>
      <Section title="Select">
        <States>
          {({ disabled, ...p }) => (
            <Select items={ACCESS} defaultValue="any" disabled={disabled ?? false}>
              <SelectTrigger aria-label="Access" className="w-full" {...p}>
                <SelectValue />
              </SelectTrigger>
            </Select>
          )}
        </States>
        <Select items={ACCESS} defaultValue="any">
          <SelectTrigger aria-label="Access, small" size="sm">
            <SelectValue />
          </SelectTrigger>
        </Select>
        <Open name="select" className="h-64" />
      </Section>
      <Section title="Combobox">
        <States>
          {({ disabled, 'data-show-focus': focus, ...p }) => (
            <Combobox multiple items={['developers']} disabled={disabled ?? false}>
              <ComboboxChips data-show-focus={focus}>
                <ComboboxChip removeLabel="Remove developers">developers</ComboboxChip>
                <ComboboxChipsInput aria-label="Groups" {...p} />
              </ComboboxChips>
            </Combobox>
          )}
        </States>
        <Combobox items={['developers']}>
          <ComboboxInput aria-label="Group" placeholder="Pick a group" />
        </Combobox>
        <Open name="combobox" className="h-72" />
      </Section>
      <Section title="Checkbox">
        <States>
          {(p) => (
            <Row>
              <Checkbox aria-label="Off" {...p} />
              <Checkbox aria-label="On" defaultChecked {...p} />
            </Row>
          )}
        </States>
      </Section>
      <Section title="Radio group">
        <States>
          {(p, id) => (
            <RadioGroup defaultValue="all" aria-label={`Access, ${id}`}>
              <Label className="font-normal">
                <RadioGroupItem value="all" {...p} />
                Everyone
              </Label>
              <Label className="font-normal">
                <RadioGroupItem value="groups" {...p} />
                Groups and people only
              </Label>
            </RadioGroup>
          )}
        </States>
      </Section>
    </>
  );
}

function Surfaces() {
  return (
    <>
      <Section title="Badge">
        <Row>
          {BADGES.map((variant) => (
            <Badge key={variant} variant={variant}>
              {variant}
            </Badge>
          ))}
          <Badge variant="success">
            <CheckIcon data-icon="inline-start" />
            with an icon
          </Badge>
          <Badge variant="outline" data-show-focus>
            focus
          </Badge>
          <Badge variant="outline" aria-invalid>
            error
          </Badge>
        </Row>
      </Section>
      <Section title="Card">
        <div className="grid grid-cols-2 items-start gap-4 max-md:grid-cols-1">
          <Card>
            <CardHeader>
              <CardTitle>GitLab</CardTitle>
              <CardDescription>Repositories, merge requests and pipelines</CardDescription>
              <CardAction>
                <Badge variant="success">Working</Badge>
              </CardAction>
            </CardHeader>
            <CardContent>48 tools for the group developers.</CardContent>
            <CardFooter>
              <Button variant="outline">Update tools</Button>
            </CardFooter>
          </Card>
          <Card size="sm">
            <CardHeader>
              <CardTitle>deploy-docker</CardTitle>
              <CardDescription>A small card: a row of a list</CardDescription>
            </CardHeader>
          </Card>
        </div>
      </Section>
      <Section title="Alert">
        <Alert>
          <InfoIcon />
          <AlertTitle>Two changes wait for a review</AlertTitle>
          <AlertDescription>Agents get the previous version until then.</AlertDescription>
        </Alert>
        <Alert variant="destructive">
          <CircleAlertIcon />
          <AlertTitle>The tools were not updated</AlertTitle>
          <AlertDescription>The server did not answer.</AlertDescription>
          <AlertAction>
            <Button variant="ghost" size="icon-xs" aria-label="Close">
              <XIcon />
            </Button>
          </AlertAction>
        </Alert>
      </Section>
      <Section title="Table">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Server</TableHead>
              <TableHead>State</TableHead>
              <TableHead className="text-right">Tools</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow>
              <TableCell>GitLab</TableCell>
              <TableCell>
                <Badge variant="success">Working</Badge>
              </TableCell>
              <TableCell className="text-right">48</TableCell>
            </TableRow>
            <TableRow data-state="selected">
              <TableCell>Jira, selected</TableCell>
              <TableCell>
                <Badge variant="destructive">Tool update failed</Badge>
              </TableCell>
              <TableCell className="text-right">5</TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </Section>
      <Section title="Tabs">
        <Tabs defaultValue="tools">
          <TabsList aria-label="Server">
            <TabsTrigger value="tools">Tools</TabsTrigger>
            <TabsTrigger value="access" data-show-focus>
              Focus
            </TabsTrigger>
            <TabsTrigger value="settings">Settings</TabsTrigger>
            <TabsTrigger value="off" disabled>
              Disabled
            </TabsTrigger>
          </TabsList>
          <TabsContent value="tools">48 tools</TabsContent>
        </Tabs>
        <Tabs defaultValue="form">
          <TabsList variant="default" aria-label="Editor">
            <TabsTrigger value="form">Form</TabsTrigger>
            <TabsTrigger value="raw">Raw</TabsTrigger>
          </TabsList>
        </Tabs>
      </Section>
      <Section title="Separator">
        <Separator />
        <div className="flex h-5 gap-3">
          Left
          <Separator orientation="vertical" />
          Right
        </div>
      </Section>
      <Section title="Scroll area">
        <ScrollArea className="h-24 rounded-md border">
          {/* 188px in a 94px window: the thumb is a whole 46px. Its own layer rounds a fractional
              height either way, so the picture differed by a pixel from run to run. */}
          <ul className="h-47 space-y-1 p-3">
            {['read', 'write', 'issues', 'pipelines', 'packages', 'wiki'].map((scope) => (
              <li key={scope}>{scope}</li>
            ))}
          </ul>
        </ScrollArea>
      </Section>
      <Section title="Skeleton">
        <Skeleton className="h-10.5 w-full max-w-md" />
        <Skeleton className="h-32 w-full" />
      </Section>
    </>
  );
}

const ignore = () => {};
const SERVERS = Array.from({ length: 34 });
const servers = (n: number) => (n === 1 ? 'server' : 'servers');

/** The filters of a list of servers, with nothing chosen or with a search and one filter. */
function Filters({ active }: { active: boolean }) {
  return (
    <ListFilters
      search={{ label: 'Find a server', value: active ? 'git' : '', onChange: ignore }}
      filters={[
        {
          name: 'state',
          label: 'State',
          any: 'Any state',
          value: active ? 'failed' : '',
          options: [{ value: 'failed', label: 'Tool update failed' }],
          onChange: ignore,
        },
        {
          name: 'access',
          label: 'Who can use it',
          any: 'Any access',
          value: active ? 'long' : '',
          options: [{ value: 'long', label: 'engineering-platform-infrastructure-and-tools' }],
          onChange: ignore,
        },
        {
          name: 'auth',
          label: 'Sign-in',
          any: 'Any sign-in',
          value: '',
          options: [],
          onChange: ignore,
        },
      ]}
      active={active}
      onClear={ignore}
    />
  );
}

/** A search that is made with its button. */
function SearchWithButton() {
  return (
    <ListFilters
      search={{ label: 'Describe what you need', value: '', onChange: ignore, submit: 'Search' }}
      filters={[
        {
          name: 'folder',
          label: 'Folder',
          any: 'All folders',
          value: '',
          options: [],
          onChange: ignore,
        },
      ]}
      active={false}
      onClear={ignore}
    />
  );
}

function Pager({ total, page }: { total: number; page: number }) {
  const { rows: _, ...paged } = paginate(SERVERS.slice(0, total), page);
  return <ListPager {...paged} noun={servers} onPage={ignore} />;
}

/** The filters of a log: who with a search, and the time, the second one with its dates. */
function LogFilters({ who = '', time }: { who?: string; time: TimeChoice }) {
  return (
    <ListFilters filters={[]} active={who !== ''} onClear={ignore}>
      <FilterCombobox
        label="Who"
        any="Anyone"
        value={who}
        options={[{ value: 'anna', label: 'Anna Kovaleva' }]}
        onChange={ignore}
      />
      <TimeFilter value={time} onChange={ignore} />
    </ListFilters>
  );
}

function ListParts() {
  return (
    <>
      <Section title="Page header">
        <PageHeader
          title="Servers"
          description="MCP servers behind the gateway. Each brings its tools."
          actions={
            <Button>
              <PlusIcon />
              Add a server
            </Button>
          }
        />
        <PageHeader title="A long name of a skill wraps and stays readable in every width" />
      </Section>
      <Section title="Status label">
        <Row>
          <StatusLabel tone="success">Working</StatusLabel>
          <StatusLabel tone="warning">Needs an admin&apos;s sign-in</StatusLabel>
          <StatusLabel tone="destructive">Tool update failed</StatusLabel>
          <StatusLabel tone="muted">Turned off</StatusLabel>
        </Row>
      </Section>
      <Section title="List filters">
        <Filters active={false} />
        <Filters active />
        <SearchWithButton />
      </Section>
      <Section title="List pager">
        <Pager total={6} page={1} />
        <Pager total={34} page={1} />
        <Pager total={34} page={2} />
      </Section>
      <Section title="Log filters">
        <LogFilters time={{ time: '', from: '', to: '' }} />
        <LogFilters
          who="anna"
          time={{ time: 'dates', from: '2026-12-24T09:00:00Z', to: '2026-12-24T18:00:59.999Z' }}
        />
      </Section>
      <Section title="Log pager">
        <LogPager page={1} count={18} hasOlder={false} onNewer={ignore} onOlder={ignore} />
        <LogPager page={1} count={50} hasOlder onNewer={ignore} onOlder={ignore} />
        <LogPager page={2} count={7} hasOlder={false} onNewer={ignore} onOlder={ignore} />
      </Section>
      <Section title="Table, cards on a phone">
        <div className="overflow-hidden rounded-xl border bg-card">
          <Table className="max-md:table-stacked">
            <TableHeader>
              <TableRow>
                <TableHead>Server</TableHead>
                <TableHead>State</TableHead>
                <TableHead>Who can use it</TableHead>
                <TableHead className="text-right">Tools</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow>
                <TableCell className="font-semibold">GitLab</TableCell>
                <TableCell>
                  <StatusLabel tone="success">Working</StatusLabel>
                </TableCell>
                <TableCell data-label="Open to">developers</TableCell>
                <TableCell data-label="Tools" className="text-right">
                  48
                </TableCell>
              </TableRow>
              <TableRow>
                <TableCell className="font-semibold">Jira</TableCell>
                <TableCell>
                  <StatusLabel tone="destructive">Tool update failed</StatusLabel>
                </TableCell>
                <TableCell data-label="Open to">
                  analytics, developers, engineering-platform, local:ops
                </TableCell>
                <TableCell data-label="Tools" className="text-right">
                  5
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </Section>
      <Section title="Empty state">
        <EmptyState
          title="Nothing found"
          description="Nothing matches the search and filters."
          action={<Button variant="outline">Clear filters</Button>}
        />
        <EmptyState icon={ServerIcon} title="No servers yet" />
      </Section>
      <Section title="Error alert">
        <ErrorAlert message="The server returned an unexpected response." />
        <ErrorAlert message="The server returned an unexpected response." onRetry={ignore} />
        <ErrorAlert
          title="The servers did not load"
          message="Cannot reach the server. Check your connection and try again."
          onRetry={ignore}
          retrying
        />
      </Section>
    </>
  );
}

function Popups() {
  return (
    <>
      <Section title="Dropdown menu">
        <Open name="dropdown-menu" className="h-80" />
      </Section>
      <Section title="Tooltip">
        <Open name="tooltip" className="h-28" />
      </Section>
      <Section title="Dialog">
        <Open name="dialog" className="h-96" />
      </Section>
      <Section title="Alert dialog">
        <Open name="alert-dialog" className="h-72" />
      </Section>
      <Section title="Sheet">
        <Open name="sheet" className="h-56" />
      </Section>
    </>
  );
}

/**
 * Every UI kit component in its states, for the screenshots. `data-visual-gallery` is the marker
 * scripts/check-edition-dist.mjs refuses in a product build.
 */
export function Gallery() {
  return (
    <div data-visual-gallery className="space-y-8">
      <Buttons />
      <Fields />
      <Surfaces />
      <ListParts />
      <Section title="Parts of the page of an account">
        <AccountPanels />
      </Section>
      <Popups />
    </div>
  );
}
