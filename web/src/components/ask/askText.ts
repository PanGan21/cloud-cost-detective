import type { AiAnswer, AiAnswerResult, AiAnswerText, AiDataPeriod, Job } from '../../api/types.ts';
import type { Formatters } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';

export const MAX_QUESTION_LENGTH = 500;
// The most questions in one conversation (section 5.8.5). The server sends it with each conversation.
export const QUESTION_LIMIT = 10;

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

const NBSP = '\u00a0';

// The ISO 4217 codes that the browser knows. An amount in an answer is a number followed by one of them.
const CURRENCIES: ReadonlySet<string> = new Set(
  typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('currency') : ['USD', 'EUR', 'GBP', 'JPY'],
);

// A number with its unit as the model writes it: an amount such as "5447.45 USD" or "1,234.56 EUR", or a percentage
// such as "23.1 %". The number does not start inside a word or another number.
const NUMBER_WITH_UNIT = /(?<![\w.,])(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?(?:[ \u00a0]([A-Z]{3})\b|[ \u00a0]?(%))/g;
// Intl.NumberFormat accepts at most this many decimals. A longer number stays as the model wrote it.
const MAX_DECIMALS = 20;

// The text of an answer with each number kept on one line with its unit. With format, an amount and a percentage also
// get the number format of the user. They keep the decimals that the model wrote, for example "5,447.45 USD" and "23.1 %".
export function keepUnits(text: string, format?: (number: string, decimals: number) => string): string {
  return text.replace(NUMBER_WITH_UNIT, (match, whole: string, fraction: string | undefined, code: string | undefined, percent: string | undefined) => {
    const unit = code ?? percent ?? '';
    if (code !== undefined && !CURRENCIES.has(code)) return match;
    const decimals = fraction === undefined ? 0 : fraction.length - 1;
    const written = `${whole}${fraction ?? ''}`;
    const number = format === undefined || decimals > MAX_DECIMALS ? written : format(whole.replaceAll(',', '') + (fraction ?? ''), decimals);
    return `${number}${NBSP}${unit}`;
  });
}

// The periods that the evidence covers, as one line, for example "September 2026 compared with August 2026".
export function periodsText(periods: readonly AiDataPeriod[], t: Translate, format: Pick<Formatters, 'period' | 'list'>): string {
  return format.list(
    periods.map((item) =>
      item.compared_with === undefined
        ? format.period(item.period)
        : t('ask.periodCompared', { period: format.period(item.period), compare: format.period(item.compared_with) }),
    ),
  );
}

// The answer as plain text for the clipboard. It has the question, the periods of the data, the four sections, and the
// label of each cited evidence item. Thus the text makes sense outside the tool.
export function answerPlainText(result: AiAnswerResult, answer: AiAnswer, t: Translate, format: Pick<Formatters, 'period' | 'list'>): string {
  const labels = new Map(result.evidence.map((item) => [item.id, item.label]));
  const cite = (ids: readonly string[]) =>
    ids.length === 0 ? '' : ` (${ids.map((id) => {
      const label = labels.get(id);
      return label === undefined ? id : `${id}: ${label}`;
    }).join('; ')})`;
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
  const head = [result.question];
  if (result.periods.length > 0) head.push(t('ask.dataUsed', { periods: periodsText(result.periods, t, format) }));
  return [
    head.join('\n'),
    ...sections
      .filter(([, items]) => items.length > 0)
      .map(([heading, items]) => [t(heading), ...items.map((item) => `- ${item}`)].join('\n')),
  ].join('\n\n');
}

// The stand-in names in a text, for example "account-1", "resource-17" and "connection-2", each one time.
export function standIns(text: string): string[] {
  return [...new Set(text.match(/\b(?:account|resource|connection)-\d+\b/g) ?? [])];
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
