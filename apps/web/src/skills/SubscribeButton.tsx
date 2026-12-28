import type { ArtifactView } from '@mcp/contracts';
import { useChoices } from '@/api/artifacts.ts';
import { Button } from '@/components/ui/button';
import { useSubscription } from '@/skillset/useMySkill.ts';
import { strings } from '@/strings.ts';

const t = strings.skillSet;

/**
 * "Add to my skills" / "Remove from my skills" for a skill. Adding needs an active skill with a
 * published version; a subscribed skill can always be removed.
 */
export function SubscribeButton({ artifact }: { artifact: ArtifactView }) {
  const choices = useChoices();
  const { change, busy } = useSubscription();
  if (artifact.kind !== 'skill' || choices.data === undefined) return null;

  const subscribed = choices.data.skills.includes(artifact.slug);
  if (!subscribed && (artifact.status !== 'active' || artifact.version === null)) return null;

  const toggle = () =>
    change({
      action: subscribed ? 'unsubscribe' : 'subscribe',
      skill: artifact.slug,
      done: subscribed ? t.unsubscribed : t.subscribed,
    });

  return (
    <Button disabled={busy} onClick={() => void toggle()}>
      {subscribed ? t.unsubscribe : t.subscribe}
    </Button>
  );
}
