import type { Coverage, FindingDetail, FindingList, FindingSummary, Rule, SavingsEstimate } from '../api/types.ts';

export const usd = (amount: string) => ({ amount, currency: 'USD' });

// The scope that the detection rules build for a finding on one service.
const serviceScope = (service: string): FindingSummary['scope'] => ({
  filters: [
    { dimension: 'provider', values: ['aws'] },
    { dimension: 'billing_account', values: ['prod-main'] },
    { dimension: 'service', values: [service] },
  ],
  currencies: ['USD'],
  cost_kinds: ['actual'],
});

export const spikeSummary: FindingSummary = {
  key: 'anomaly.spike.0123456789abcdef',
  rule_id: 'anomaly.spike',
  type: 'anomaly',
  title: 'Object Storage cost increased 42 % on Aug 26',
  scope: serviceScope('Object Storage'),
  event_start: '2026-08-26',
  event_end: '2026-08-28',
  impact: usd('64.0000000000'),
  impact_label: 'one_time',
  priority: '64.0000000000',
  confidence: 'high',
  risk: 'low',
  status: 'open',
  detection_state: 'active',
  first_seen_at: '2026-10-02T09:12:00Z',
  updated_at: '2026-10-09T09:12:00Z',
};

export const newCostSummary: FindingSummary = {
  ...spikeSummary,
  key: 'anomaly.new_cost.fedcba9876543210',
  rule_id: 'anomaly.new_cost',
  title: 'New service: Vector DB, 190 USD',
  scope: serviceScope('Vector DB'),
  event_start: '2026-09-04',
  event_end: '2026-09-04',
  impact: usd('190'),
  impact_label: 'if_it_continues',
  priority: '114',
  confidence: 'medium',
  risk: 'medium',
};

export const findingList = (findings: FindingSummary[], open = findings.length): FindingList => ({
  findings,
  total: findings.length,
  counts: { open, acknowledged: 2, dismissed: 4, resolved: 1, ended: 3 },
  currencies: ['USD'],
  savings_totals: [],
  has_savings: findings.some((finding) => finding.type === 'optimize'),
});

export const spikeDetail: FindingDetail = {
  ...spikeSummary,
  rule_version: '1.0',
  rule_name: 'Spikes',
  observation: {
    summary: 'Daily Object Storage cost rose from 45.00 USD to 66.33 USD.',
    observed: { money: usd('199') },
    baseline: { money: usd('135') },
    difference: { money: usd('64') },
    change_ratio: '0.4741',
    period: { from: '2026-08-26', to: '2026-08-28' },
    baseline_period: { from: '2026-07-29', to: '2026-08-25' },
    method: 'Modified z-score against the 28 days before',
    chart: {
      function: 'trend',
      params: { period: { from: '2026-08-25', to: '2026-08-29' }, grain: 'day', measure: 'effective', tag_values: 'as_charged', top_n: 6 },
    },
  },
  why_it_matters: 'A spike that repeats adds about 64 USD each time.',
  evidence: [
    {
      id: 'E1',
      label: 'Cost on the spike days',
      value: { money: usd('199') },
      previous: { money: usd('135') },
      value_is_total: true,
      query_ref: {
        function: 'summary',
        params: { period: { from: '2026-08-26', to: '2026-08-28' }, measure: 'effective', tag_values: 'as_charged', scope: { filters: [{ dimension: 'service', values: ['Object Storage'] }] } },
      },
    },
    { id: 'E2', label: 'Largest resource', value: { text: 'logs-archive-eu' } },
  ],
  params: { min_increase_percent: '20.0000000000' },
  confidence_reasons: ['The history has 120 days.'],
  risk_reasons: ['Investigating changes nothing.'],
  missing_data: ['The retention setting of logs-archive-eu.'],
  next_steps: { investigate: ['Open logs-archive-eu.'], change: ['Add a lifecycle rule.'], generic: true },
  history: [{ at: '2026-10-02T09:12:00Z', run: { run_id: 14, kind: 'found' } }],
};

export const spikeRule: Rule = {
  id: 'anomaly.spike',
  version: '1.0',
  kind: 'event',
  type: 'anomaly',
  name: 'Spikes',
  description: 'A sudden increase in total or service cost.',
  enabled: true,
  requires: ['cost_daily'],
  params: [
    {
      name: 'min_increase_percent',
      label: 'Minimum rise',
      explanation: 'Smaller changes are normal noise.',
      unit: 'percent',
      default: '20.0000000000',
      value: '20.0000000000',
      min: '1',
      max: '1000',
    },
    {
      name: 'min_history_days',
      label: 'Minimum history',
      explanation: 'Less history gives an unstable baseline.',
      unit: 'days',
      default: '14',
      value: '21',
      min: '7',
      max: '365',
    },
  ],
  last_run: { run_id: 14, rule_id: 'anomaly.spike', version: '1.0', status: 'evaluated', needs: [], params: {}, finding_count: 1 },
};

// Data up to Oct 8, so an event that ends before that day has ended.
export const findingsCoverage: Coverage = {
  empty: false,
  first_date: '2026-06-03',
  data_end_date: '2026-10-08',
  reference_date: '2026-10-06',
  settle_window_days: 2,
  provisional_days: 2,
  missing_days: [],
  accounts: [],
  currencies: [],
  time_zones: ['UTC'],
  tag_keys: [],
  rollup_tag_keys: [],
  purchases_not_spread: false,
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
};

// An optimization finding with a savings estimate (sections 5.4.3 and 5.5).
export const retentionSummary: FindingSummary = {
  key: 'optimize.log_retention.0123456789abcdef',
  rule_id: 'optimize.log_retention',
  type: 'optimize',
  title: 'Logs in logs-archive-eu may be kept too long',
  scope: serviceScope('Object Storage'),
  impact: usd('191.5000000000'),
  impact_label: 'potential_savings',
  priority: '103.4100000000',
  confidence: 'medium',
  risk: 'high',
  status: 'open',
  detection_state: 'active',
  first_seen_at: '2026-10-02T09:12:00Z',
  updated_at: '2026-10-09T09:12:00Z',
  savings_range: { low: usd('95.7500000000'), expected: usd('191.5000000000'), high: usd('395.9600000000'), price_source: 'observed_unit_rate' },
};

export const retentionSavings: SavingsEstimate = {
  baseline_cost: usd('413.2000000000'),
  low: usd('95.7500000000'),
  expected: usd('191.5000000000'),
  high: usd('395.9600000000'),
  formula: 'baseline_cost      = 413.20 USD a month  (observed)\navoidable_expected = 413.20 × (1 − 31.0 GB × 90 ÷ 5,200 GB)\n                   = 191.50 USD',
  assumptions: [
    { id: 'keep_days', text: 'Keep logs for', value: '90', unit: 'days', min: '7', max: '3650', default: '90', source: 'default' },
    { id: 'daily_volume', text: 'New logs each day', value: '31', unit: 'text', default: '', source: 'observed' },
  ],
  price_source: 'observed_unit_rate',
  price_source_detail: 'Object Storage STD at 0.0230 USD a GB-month',
  status: 'potential',
};

export const retentionDetail: FindingDetail = {
  ...spikeDetail,
  ...retentionSummary,
  rule_name: 'Log retention',
  evidence: [
    {
      id: 'E1',
      label: 'Stored size, last 6 weeks',
      value: { number: '5.2', unit: 'TB' },
      previous: { number: '3.9', unit: 'TB' },
      query_ref: {
        function: 'metric_samples',
        params: { resource: 'logs-archive-eu', metric: 'storage_used_bytes', period: { from: '2026-08-28', to: '2026-10-08' }, limit: 100 },
      },
    },
    { id: 'E2', label: 'Retention setting', value: { text: 'Not in inventory' }, query_ref: { function: 'inventory_records', params: { resource: 'logs-archive-eu' } } },
  ],
  params: {},
  savings: retentionSavings,
};
