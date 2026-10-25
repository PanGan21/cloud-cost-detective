import type { AiAnswer, AiAnswerText, Job } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';

export const MAX_QUESTION_LENGTH = 500;

// The messages of an ai_answer job, in order (section 5.8.5). The server sends them in English.
export const ANSWER_STEPS: readonly { message: string; label: MessageId }[] = [
  { message: 'Getting evidence', label: 'ask.step.evidence' },
  { message: 'Waiting for the model', label: 'ask.step.model' },
  { message: 'Validating the answer', label: 'ask.step.validate' },
];

// The step that runs now, or -1 while the job waits in the queue.
export function currentStep(job: Pick<Job, 'status' | 'message'> | undefined): number {
  if (job === undefined || job.status === 'queued') return -1;
  return ANSWER_STEPS.findIndex((step) => job.message.startsWith(step.message));
}

// The answer as plain text for the clipboard, with the four sections and the evidence IDs.
export function answerPlainText(answer: AiAnswer, t: Translate): string {
  const cite = (ids: readonly string[]) => (ids.length === 0 ? '' : ` [${ids.join('] [')}]`);
  const sections: [MessageId, string[]][] = [
    ['ask.section.facts', answer.facts.map((fact) => `${fact.text}${cite(fact.evidence)}`)],
    [
      'ask.section.causes',
      answer.possible_causes.map((cause) => {
        const test = cause.test.text === '' ? '' : `\n  ${t('ask.testIt')} ${cause.test.text}`;
        return `${cause.text}${cite(cause.evidence)}${test}`;
      }),
    ],
    ['ask.section.unknowns', answer.unknowns.map((item) => item.text)],
    ['ask.section.steps', answer.next_steps.map((item) => item.text)],
  ];
  return sections
    .filter(([, items]) => items.length > 0)
    .map(([heading, items]) => [t(heading), ...items.map((item) => `- ${item}`)].join('\n'))
    .join('\n\n');
}

// The stand-in names in a text, for example "account-1" and "resource-17", each one time.
export function standIns(text: string): string[] {
  return [...new Set(text.match(/\b(?:account|resource)-\d+\b/g) ?? [])];
}

// True when a text of the answer has a number or a name that answer validation cannot match.
export function hasUnmatched(answer: AiAnswer): boolean {
  const texts: AiAnswerText[] = [
    ...answer.facts,
    ...answer.possible_causes,
    ...answer.possible_causes.map((cause) => cause.test),
    ...answer.unknowns,
    ...answer.next_steps,
  ];
  return texts.some((text) => text.parts.some((part) => part.not_in_evidence === true));
}
