import { useRules } from '../../api/queries.ts';
import type { DataNeed, RuleRun } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import type { MessageId } from '../../i18n/messages.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { aboutLinks, didNotRun, ruleSettingsHref, skippedData } from './findingText.ts';
import styles from './Findings.module.css';

// The action that adds the data of a need (section 5.4.3, Data needs). A schedule is a setting of a later release, so
// this need has no action. Kubernetes data comes from an OpenCost connection.
const NEED_ACTIONS: Partial<Record<DataNeed, { href: string; label: MessageId }>> = {
  cost_daily: { href: '/import', label: 'findings.notRun.import' },
  consumed_quantity: { href: '/import', label: 'findings.notRun.import' },
  hourly_cost: { href: '/import', label: 'findings.notRun.import' },
  resource_id: { href: '/import', label: 'findings.notRun.importBilling' },
  inventory: { href: '/import', label: 'findings.notRun.importInventory' },
  metric_cpu: { href: '/import', label: 'findings.notRun.importMetrics' },
  metric_storage: { href: '/import', label: 'findings.notRun.importMetrics' },
  metric_gpu: { href: '/import', label: 'findings.notRun.importMetrics' },
  metric_inference: { href: '/import', label: 'findings.notRun.importMetrics' },
  identity_links: { href: '/data/resources', label: 'findings.notRun.match' },
  kubernetes: { href: '/settings?add=opencost#connections', label: 'findings.notRun.addOpenCost' },
};

// The first need that is not available gives the line and its action (section 13.5.5).
function needAction(run: RuleRun): { href: string; label: MessageId } | undefined {
  const first = run.needs[0];
  return first === undefined ? undefined : NEED_ACTIONS[first];
}

// The text after the colon of a line starts in lower case, unless it starts with a name such as "CPU".
function afterColon(text: string): string {
  return /^[A-Z][a-z]/.test(text) ? text.charAt(0).toLowerCase() + text.slice(1) : text;
}

function reasonOf(run: RuleRun, t: Translate): string {
  if (run.reason !== undefined && run.reason !== '') return afterColon(run.reason);
  if (run.status === 'not_enough_history' && run.required_history_days !== undefined) {
    return t('findings.notRun.history', { required: run.required_history_days, have: run.history_days ?? 0 });
  }
  const first = run.needs[0];
  return first === undefined ? '' : t('findings.notRun.needs', { needs: t('need.name', { need: first }) });
}

// Each rule that did not run, what data would let it run, and the action that adds the data (section 13.5.5).
// Rules that ran but omitted some data show their notes here too (section 5.4.1).
export function RulesNotRun() {
  const t = useT();
  const rules = useRules();
  if (rules.isError) return <ProblemNote error={rules.error} />;
  const all = rules.data?.rules ?? [];
  const skipped = all.filter(didNotRun);
  const partial = all.filter((rule) => !didNotRun(rule) && skippedData(rule).length > 0);
  const count = skipped.length + partial.length;
  if (count === 0) return null;
  // More data does not help a rule that is off or that failed.
  const plain = skipped.some((rule) => rule.last_run.status === 'turned_off' || rule.last_run.status === 'failed');
  const summary = partial.length > 0 ? 'findings.notRunOrSkipped' : plain ? 'findings.notRunPlain' : 'findings.notRun';
  return (
    <details className={styles.notRun}>
      <summary>{t(summary, { count })}</summary>
      <ul className={styles.notRunList}>
        {skipped.map((rule) => {
          const action = needAction(rule.last_run);
          return (
            <li key={rule.id}>
              {t('findings.notRun.line', { name: rule.name, reason: reasonOf(rule.last_run, t) })}{' '}
              {rule.last_run.status === 'turned_off' && rule.plugin !== undefined && rule.plugin_state !== 'on' ? (
                <AppLink href="/settings#plugins">{t('findings.notRun.plugins')}</AppLink>
              ) : rule.last_run.status === 'failed' && rule.plugin !== undefined ? (
                <Msg id="findings.notRun.pluginFailed" values={{ plugins: <AppLink href="/settings#plugins">{t('connections.pluginSettings')}</AppLink> }} />
              ) : rule.last_run.status === 'turned_off' ? (
                <AppLink href={ruleSettingsHref(rule.id)}>{t('findings.notRun.turnOn')}</AppLink>
              ) : action === undefined ? null : (
                <AppLink href={action.href}>{t(action.label)}</AppLink>
              )}
            </li>
          );
        })}
        {partial.map((rule) => (
          <li key={rule.id}>
            {t('findings.notRun.line', { name: rule.name, reason: afterColon(skippedData(rule).join(' ')) })}
            {skippedData(rule).some(aboutLinks) ? (
              <>
                {' '}
                <AppLink href="/data/resources">{t('findings.notRun.match')}</AppLink>
              </>
            ) : null}
          </li>
        ))}
      </ul>
    </details>
  );
}
