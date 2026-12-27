import { useState, type RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { strings } from '@/strings.ts';
import { CopyBlock, CopyGroup } from './CopyBlock.tsx';
import { Waiting } from './GuideStep.tsx';
import type { Question } from './questions.ts';

const t = strings.home.guide.questions;

/** Step 3: what to ask the agent, so that it makes its first call. */
export function GuideQuestions({
  questions,
  nothing,
  hasAgent,
  called,
  tokenOpen,
  failing,
  body,
  onFinish,
}: {
  questions: Question[];
  /** Why there are none; null while that is not known. */
  nothing: string | null;
  hasAgent: boolean;
  /** The call has come, but step 1 still has something the person may need. */
  called: boolean;
  tokenOpen: boolean;
  /** The last look for a call failed. */
  failing: boolean;
  body: RefObject<HTMLDivElement | null>;
  onFinish: () => void;
}) {
  const [copied, setCopied] = useState(false);
  const waits = copied ? t.waiting : t.notices;
  if (called) {
    return (
      <>
        <p>{t.called}</p>
        {tokenOpen && <p>{t.tokenOpen}</p>}
        <HandOverButton size="default" heir={body} onClick={onFinish}>
          {t.finish}
        </HandOverButton>
      </>
    );
  }
  return (
    <CopyGroup>
      {questions.length > 0 && (
        <>
          <p>{t.hint(questions.length)}</p>
          <ul role="list" className="flex flex-col gap-3 self-stretch">
            {questions.map(({ service, text }) => (
              <li key={service.slug}>
                <CopyBlock
                  label={text}
                  value={text}
                  note={service.name}
                  onCopied={() => setCopied(true)}
                />
              </li>
            ))}
          </ul>
        </>
      )}
      {questions.length === 0 && nothing !== null && <p>{nothing}</p>}
      {!hasAgent && <p>{t.agentFirst}</p>}
      {hasAgent && questions.length > 0 && (
        <Waiting text={failing ? strings.home.guide.agent.notAnswering : waits} />
      )}
    </CopyGroup>
  );
}
