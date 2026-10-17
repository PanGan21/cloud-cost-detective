import { useRules } from '../../api/queries.ts';
import type { DataNeed, RuleRun } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { didNotRun, ruleSettingsHref, skippedData } from './findingText.ts';
import styles from './Findings.module.css';

// A schedule is a setting of a later release, so only data that an import adds has an action here.
const IMPORTABLE: readonly DataNeed[] = ['cost_daily', 'consumed_quantity', 'hourly_cost'];

// The text after the colon of a line starts in lower case, unless it starts with a name such as "CPU".
function afterColon(text: string): string {
  return /^[A-Z][a-z]/.test(text) ? text.charAt(0).toLowerCase() + text.slice(1) : text;
}

function reasonOf(run: RuleRun, t: Translate, format: Formatters): string {
  if (run.reason !== undefined && run.reason !== '') return afterColon(run.reason);
  if (run.status === 'not_enough_history' && run.required_history_days !== undefined) {
    return t('findings.notRun.history', { required: run.required_history_days, have: run.history_days ?? 0 });
  }
  return t('findings.notRun.needs', { needs: format.list(run.needs.map((need) => t('need.name', { need }))) });
}

// Each rule that did not run, what data would let it run, and the action that adds the data (section 13.5.5).
// Rules that ran but left out some data show their notes here too (section 5.4.1).
export function RulesNotRun() {
  const t = useT();
  const format = useFormat();
  const rules = useRules();
  if (rules.isError) return <ProblemNote error={rules.error} />;
  const all = rules.data?.rules ?? [];
  const skipped = all.filter(didNotRun);
  const partial = all.filter((rule) => !didNotRun(rule) && skippedData(rule).length > 0);
  const count = skipped.length + partial.length;
  if (count === 0) return null;
  const turnedOff = skipped.some((rule) => rule.last_run.status === 'turned_off');
  const summary = partial.length > 0 ? 'findings.notRunOrSkipped' : turnedOff ? 'findings.notRunPlain' : 'findings.notRun';
  return (
    <details className={styles.notRun}>
      <summary>{t(summary, { count })}</summary>
      <ul className={styles.notRunList}>
        {skipped.map((rule) => (
          <li key={rule.id}>
            {t('findings.notRun.line', { name: rule.name, reason: reasonOf(rule.last_run, t, format) })}{' '}
            {rule.last_run.status === 'turned_off' ? (
              <AppLink href={ruleSettingsHref(rule.id)}>{t('findings.notRun.turnOn')}</AppLink>
            ) : rule.last_run.needs.some((need) => IMPORTABLE.includes(need)) ? (
              <AppLink href="/import">{t('findings.notRun.import')}</AppLink>
            ) : null}
          </li>
        ))}
        {partial.map((rule) => (
          <li key={rule.id}>{t('findings.notRun.line', { name: rule.name, reason: afterColon(skippedData(rule).join(' ')) })}</li>
        ))}
      </ul>
    </details>
  );
}
