import type { ArtifactView } from '@mcp/contracts';
import { useChoices } from '@/api/artifacts.ts';
import { useSubscription } from '@/api/artifactMutations.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { Button } from '@/components/ui/button';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.skillSet;

/**
 * "Add to my skills" / "Remove from my skills" for a skill. Adding needs an active skill with a
 * published version; a subscribed skill can always be removed.
 */
export function SubscribeButton({ artifact }: { artifact: ArtifactView }) {
  const choices = useChoices();
  const subscription = useSubscription();
  if (artifact.kind !== 'skill' || choices.data === undefined) return null;

  const subscribed = choices.data.skills.includes(artifact.slug);
  if (!subscribed && (artifact.status !== 'active' || artifact.version === null)) return null;

  async function toggle() {
    try {
      await subscription.mutateAsync({
        action: subscribed ? 'unsubscribe' : 'subscribe',
        skill: artifact.slug,
      });
      notify.success(subscribed ? t.unsubscribed : t.subscribed);
    } catch (e) {
      notify.error(artifactErrorText(e));
    }
  }

  return (
    <Button disabled={subscription.isPending} onClick={() => void toggle()}>
      {subscribed ? t.unsubscribe : t.subscribe}
    </Button>
  );
}
