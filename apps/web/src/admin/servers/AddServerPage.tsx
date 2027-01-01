import { CheckIcon } from 'lucide-react';
import { useEffect, useId, useRef, type FormEvent } from 'react';
import { Link, useNavigate } from 'react-router';
import { BackLink } from '@/components/BackLink.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Facts, type Fact } from '@/components/Facts.tsx';
import { PageHeader } from '@/components/PageHeader.tsx';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { STEPS } from './addServer.ts';
import { AccessStep, AddressStep, SignInStep } from './AddSteps.tsx';
import { addressOf } from './formModel.ts';
import { Notice } from './Notice.tsx';
import { serverPath } from './serverList.ts';
import { useAddServer, type AddServer } from './useAddServer.ts';
import { firstRefused, useShowProblem } from './useProblem.ts';

const t = strings.servers.add;
const LIST = '/admin/servers';

const BODIES = { address: AddressStep, signIn: SignInStep, access: AccessStep };

/** The steps; those that were done are buttons. */
function StepList({ step, reached, adding, goTo }: AddServer) {
  return (
    <ol aria-label={t.steps} className="flex flex-wrap gap-x-6.5 gap-y-2">
      {STEPS.map((name, i) => {
        const current = name === step;
        const inside = (
          <>
            <span
              aria-hidden
              className={cn(
                'grid size-6.5 shrink-0 place-items-center rounded-full text-[0.8125rem]',
                current ? 'bg-primary text-primary-foreground' : 'bg-muted',
              )}
            >
              {i < reached && !current ? <CheckIcon className="size-4" /> : i + 1}
            </span>
            {t.names[name]}
          </>
        );
        const look = 'flex items-center gap-2.25';
        return (
          <li key={name} aria-current={current ? 'step' : undefined}>
            {i <= reached && !current ? (
              <button
                type="button"
                disabled={adding}
                onClick={() => goTo(name)}
                className={cn(look, 'cursor-pointer rounded-sm hover:underline')}
              >
                {inside}
              </button>
            ) : (
              <span className={cn(look, current ? 'font-semibold' : 'text-muted-foreground')}>
                {inside}
              </span>
            )}
          </li>
        );
      })}
    </ol>
  );
}

/** What the steps before this one say. */
function Entered({ f, step }: AddServer) {
  if (step === 'address') return null;
  const [name, prefix, address] = [f.name.trim(), f.slug.trim(), addressOf(f.url)];
  const facts: Fact[] = [
    [
      t.server,
      <>
        {name !== '' && <VisibleText text={name} />}
        {name !== '' && prefix !== '' && ', '}
        <code className="font-mono">
          <VisibleText text={prefix} />
        </code>
      </>,
    ],
    [
      t.names.address,
      <code className="font-mono">
        <VisibleText text={address} />
      </code>,
    ],
  ];
  if (step === 'access') facts.push([t.names.signIn, strings.servers.list.signIn[f.kind]]);
  return <Facts facts={facts} />;
}

/** `/admin/servers/new`: a server in three steps. Nothing is sent before the last button. */
export function AddServerPage() {
  const navigate = useNavigate();
  const done = useRef(false);
  const add = useAddServer(({ slug }) => {
    // The person has agreed to leave, and is on the way.
    if (done.current) return;
    done.current = true;
    void navigate(serverPath(slug));
  });
  const { step, adding, problem, secretLost } = add;
  const title = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const panel = useRef<HTMLElement>(null);
  const message = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);

  const shown = useRef(step);
  useEffect(() => {
    if (shown.current === step) return;
    shown.current = step;
    heading.current?.focus();
  }, [step]);
  // After it: a refused field is where the person goes.
  useShowProblem(problem, panel, message);

  const guard = useLeaveGuard({
    dirty: add.dirty,
    doneRef: done,
    // A refusal may have come while the question was open.
    finalFocus: () => firstRefused(panel.current) ?? true,
    ...(adding && { title: t.leaveTitle, description: t.leaveHint }),
  });

  function submit(e: FormEvent) {
    e.preventDefault();
    // The fields go off while the server is added, and one of them may have the focus.
    if (step === 'access' && panel.current?.contains(document.activeElement)) {
      button.current?.focus();
    }
    add.next();
  }

  const at = STEPS.indexOf(step);
  const Body = BODIES[step];
  return (
    <div className="mx-auto flex w-full max-w-[51.25rem] flex-col gap-7">
      <BackLink to={LIST}>{strings.servers.title}</BackLink>
      <PageHeader title={strings.servers.create} />
      <StepList {...add} />
      <Entered {...add} />
      <form className="flex flex-col gap-5" noValidate onSubmit={submit}>
        <section
          ref={panel}
          aria-labelledby={title}
          inert={adding}
          className={cn(CARD, 'flex flex-col gap-4 px-4 py-5 md:px-6')}
        >
          <h2 ref={heading} id={title} tabIndex={-1} className={cn(PANEL_TITLE, 'outline-none')}>
            <span className="sr-only">{t.stepOf(at + 1, STEPS.length)}</span> {t.titles[step]}
          </h2>
          <Body add={add} />
          {step !== 'signIn' && <Notice>{secretLost && t.secretGoneThere[secretLost]}</Notice>}
          <div ref={message} className="empty:hidden">
            {step === 'access' && problem?.title !== undefined && (
              <ErrorAlert
                title={problem.title}
                failures={problem.n}
                message={
                  <>
                    <VisibleText text={problem.text ?? ''} /> {!secretLost && t.stillHere}
                    {problem.there !== undefined && (
                      <Link to={serverPath(problem.there)} className="block underline">
                        {t.open(problem.there)}
                      </Link>
                    )}
                  </>
                }
              />
            )}
          </div>
        </section>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
          {step === 'address' ? (
            <Link to={LIST} className={cn(buttonVariants({ variant: 'outline' }), 'mr-auto')}>
              {strings.confirm.cancel}
            </Link>
          ) : (
            <Button
              type="button"
              variant="outline"
              className="mr-auto"
              disabled={adding}
              onClick={() => add.goTo(STEPS[at - 1] ?? 'address')}
            >
              {t.back}
            </Button>
          )}
          {/* On a phone under the buttons, which stay where they are. */}
          <p
            role="status"
            className="text-muted-foreground empty:absolute max-md:order-last max-md:basis-full max-md:text-right"
          >
            {adding && t.takesTime}
          </p>
          {/* It goes off under the press, and keeps the focus. */}
          <Button
            ref={button}
            type="submit"
            disabled={adding}
            focusableWhenDisabled
            // The second click of a double one is not for the button of the next step.
            onClick={(e) => e.detail > 1 && e.preventDefault()}
          >
            {step !== 'access' && t.next}
            {step === 'access' && (adding ? t.adding : t.submit)}
          </Button>
        </div>
      </form>
      {guard}
    </div>
  );
}
