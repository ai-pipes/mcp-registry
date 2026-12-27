import { hiddenCharacter } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { toolKind, type Service } from '@/tools/services.ts';

const t = strings.home.guide.questions;

const SHOWN = 3;

export interface Question {
  service: Service;
  text: string;
}

/** A person pastes the question as it is, so a name that hides something stays out of it. */
const plainName = ({ name, slug }: Service) =>
  hiddenCharacter().test(name) || /[\t\n\r]/.test(name) ? slug : name;

const isKnown = ({ slug }: Service) => Object.hasOwn(t.known, slug);

/** The services a question can be about: the agent can use them now, and they have a tool to call. */
const askable = (services: Service[]) =>
  services.filter(
    ({ state, tools }) => (state === 'ready' || state === 'shared') && !!tools && tools.length > 0,
  );

const onlyReads = ({ tools }: Service) =>
  tools?.some((tool) => toolKind(tool) === 'reads') === true;

const rank = (s: Service) => (isKnown(s) ? 0 : 2) + (s.state === 'ready' ? 0 : 1);

/**
 * What to ask an agent first: known services before the others, among them those the person signed
 * in to before the shared ones. A service of which no tool says that it only reads comes only when
 * there is no other: the agent has to look for a harmless tool then.
 */
export function questionsFor(services: Service[]): Question[] {
  const all = askable(services);
  const safe = all.filter((s) => isKnown(s) || onlyReads(s));
  const general = safe.length > 0 ? t.general : t.careful;
  return (safe.length > 0 ? safe : all)
    .toSorted((a, b) => rank(a) - rank(b))
    .slice(0, SHOWN)
    .map((service) => ({
      service,
      text: (isKnown(service) && t.known[service.slug]) || general(plainName(service)),
    }));
}
