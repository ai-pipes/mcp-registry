import { useSubscription } from '@/api/artifactMutations.ts';
import { useChoices } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { Button } from '@/components/ui/button';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.skillSet;

/** "Subscribe" / "Unsubscribe" for an active folder: its skills join or leave the caller's set. */
export function FolderSubscribeButton({ folder }: { folder: string }) {
  const choices = useChoices();
  const subscription = useSubscription();
  if (choices.data === undefined) return null;
  const subscribed = choices.data.folders.includes(folder);

  async function toggle() {
    try {
      await subscription.mutateAsync({ action: subscribed ? 'unsubscribe' : 'subscribe', folder });
      notify.success(subscribed ? t.folderUnsubscribed : t.folderSubscribed);
    } catch (e) {
      notify.error(artifactErrorText(e));
    }
  }

  return (
    <Button variant="outline" disabled={subscription.isPending} onClick={() => void toggle()}>
      {subscribed ? t.folderUnsubscribe : t.folderSubscribe}
    </Button>
  );
}
