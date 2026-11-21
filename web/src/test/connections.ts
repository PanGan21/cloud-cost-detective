import type { Connection, Connector, FetchRun } from '../api/types.ts';

function op(path: string) {
  return { method: 'GET', path };
}

const auth = {
  name: 'auth',
  label: 'Sign-in',
  type: 'select' as const,
  default: 'none',
  help: 'None, a password, or a token.',
  required: true,
  local_path: false,
  options: ['none', 'basic', 'bearer'],
};

export const prometheusConnector: Connector = {
  id: 'prometheus',
  name: 'Prometheus',
  description: 'CPU, memory, and GPU use of servers',
  permissions: ['Query results of the 3 queries, through GET only'],
  allowed_operations: [op('<base>/api/v1/query'), op('<base>/api/v1/query_range')],
  default_interval_hours: 24,
  max_interval_hours: 168,
  produces: ['metrics'],
  policy_file: 'prometheus.md',
  group: 'usage',
  program: false,
  local_auth: [],
  available: true,
  fields: [
    { name: 'url', label: 'Address', type: 'url', default: 'http://127.0.0.1:9090', help: 'Prometheus on this computer, or a port forward.', required: true, local_path: false },
    auth,
    { name: 'username', label: 'User name', type: 'text', default: '', help: 'Necessary for the sign-in with a password.', required: true, local_path: false },
    { name: 'secret', label: 'Password or token', type: 'secret', help: 'The password or the token of the sign-in.', required: false, local_path: false },
    { name: 'ca_file', label: 'CA file', type: 'path', default: '', help: 'Empty: the CAs of the system.', required: false, local_path: true },
    {
      name: 'queries',
      label: 'Queries',
      type: 'queries',
      help: 'The PromQL queries.',
      required: true,
      local_path: false,
      default: [
        { label: 'CPU', metric: 'cpu_utilization_pct', expression: '100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))', alias_label: 'instance' },
        { label: 'Memory', metric: 'memory_utilization_pct', expression: '100 * (1 - avg by (instance) (node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes))', alias_label: 'instance' },
        { label: 'GPU', metric: 'gpu_utilization_pct', expression: 'avg by (Hostname) (DCGM_FI_DEV_GPU_UTIL)', alias_label: 'Hostname' },
      ],
    },
  ],
};

export const openCostConnector: Connector = {
  id: 'opencost',
  name: 'OpenCost',
  description: 'Kubernetes requests, use, and cost',
  permissions: ['Allocation data of the cluster, through GET /allocation only'],
  allowed_operations: [op('<base>/allocation')],
  default_interval_hours: 24,
  max_interval_hours: 168,
  produces: ['metrics', 'billing'],
  policy_file: 'opencost.md',
  group: 'usage',
  program: false,
  local_auth: [],
  available: true,
  fields: [
    { name: 'url', label: 'Address', type: 'url', default: 'http://127.0.0.1:9003', help: 'kubectl port-forward -n opencost service/opencost 9003', required: true, local_path: false },
    auth,
    { name: 'currency', label: 'Currency', type: 'text', default: 'USD', help: 'The currency of your OpenCost configuration.', required: true, local_path: false },
  ],
};

export const kubernetesConnector: Connector = {
  id: 'kubernetes',
  name: 'Kubernetes',
  description: 'Nodes and volumes',
  permissions: ['A list of the nodes and the persistent volumes'],
  allowed_operations: [op('<base>/version'), op('<base>/api/v1/nodes'), op('<base>/api/v1/persistentvolumes')],
  default_interval_hours: 24,
  max_interval_hours: 168,
  produces: ['inventory'],
  policy_file: 'kubernetes.yaml',
  group: 'usage',
  program: false,
  local_auth: [],
  available: false,
  reason: 'Needs a server on 127.0.0.1.',
  fields: [
    { name: 'kubeconfig', label: 'Kubeconfig', type: 'path', default: '', help: 'Empty: the file that kubectl uses.', required: false, local_path: true },
    { name: 'context', label: 'Context', type: 'text', default: '', help: 'Empty: the current context.', required: false, local_path: false },
  ],
};

export const dockerConnector: Connector = {
  id: 'docker',
  name: 'Docker',
  description: 'CPU and memory use of containers on a host',
  permissions: ['The containers and their CPU and memory use, through four GET requests'],
  allowed_operations: [op('/version')],
  default_interval_hours: 1,
  max_interval_hours: 2,
  produces: ['metrics'],
  policy_file: 'docker.md',
  group: 'usage',
  program: false,
  local_auth: [],
  available: true,
  fields: [{ name: 'socket', label: 'Socket', type: 'path', default: '/var/run/docker.sock', help: 'The Unix socket of Docker.', required: false, local_path: true }],
};

export const allConnectors = [prometheusConnector, openCostConnector, kubernetesConnector, dockerConnector];

const awsAuth = {
  name: 'auth',
  label: 'Sign-in',
  type: 'select' as const,
  default: 'profile',
  help: 'An AWS profile on this computer, or an access key in the secret store.',
  required: true,
  local_path: false,
  options: ['profile', 'access_key'],
};

const awsSignIn = [
  awsAuth,
  { name: 'profile', label: 'Profile', type: 'text' as const, default: 'default', help: 'A profile of the shared AWS config, for example default.', required: false, local_path: false, when: { auth: ['profile'] } },
  { name: 'access_key_id', label: 'Access key ID', type: 'text' as const, default: '', help: 'The ID of the access key, for example AKIAIOSFODNN7EXAMPLE.', required: false, local_path: false, when: { auth: ['access_key'] } },
  { name: 'secret', label: 'Secret access key', type: 'secret' as const, help: '', required: false, local_path: false, when: { auth: ['access_key'] } },
];

const history = {
  name: 'history_months',
  label: 'History',
  type: 'number' as const,
  default: 3,
  min: 0,
  max: 36,
  help: 'The first fetch reads this month and these months before it. Later fetches read them again when they change.',
  required: false,
  local_path: false,
};

export const awsExportConnector: Connector = {
  id: 'aws_export',
  name: 'AWS billing export',
  description: 'Cost and usage files in S3',
  group: 'billing',
  program: false,
  local_auth: ['profile'],
  permissions: ['The list of files of the export, through GET only', 'The export files, through GET only'],
  allowed_operations: [op('ListObjectsV2'), op('GetObject')],
  default_interval_hours: 24,
  max_interval_hours: 168,
  produces: ['billing'],
  policy_file: 'aws-export.md',
  available: true,
  fields: [
    { name: 'bucket', label: 'Bucket', type: 'text', default: '', help: 'The S3 bucket of the export.', required: false, local_path: false },
    { name: 'prefix', label: 'Path prefix', type: 'text', default: '', help: 'Empty when the export has no prefix.', required: false, local_path: false },
    { name: 'export', label: 'Export name', type: 'text', default: '', help: 'The name of the data export or of the Cost and Usage Report.', required: false, local_path: false },
    { name: 'region', label: 'Region', type: 'text', default: 'us-east-1', help: 'The region of the bucket, for example eu-west-1.', required: true, local_path: false },
    ...awsSignIn,
    history,
  ],
};

export const awsCostApiConnector: Connector = {
  id: 'aws_cost_api',
  name: 'AWS cost totals',
  description: 'Daily totals from Cost Explorer, with no export',
  group: 'quick_start',
  program: false,
  local_auth: ['profile'],
  permissions: ['Daily totals by service and account, through one POST request type'],
  allowed_operations: [{ method: 'POST', path: 'GetCostAndUsage' }],
  default_interval_hours: 24,
  max_interval_hours: 168,
  produces: ['billing'],
  policy_file: 'aws-cost-api.md',
  available: true,
  fields: [
    {
      name: 'payer_account_id',
      label: 'Management account',
      type: 'text',
      default: '',
      help: 'The ID of the management account of your AWS organization, for example 111122223333.',
      required: false,
      local_path: false,
    },
    ...awsSignIn,
    { ...history, max: 12, help: 'The first fetch reads this month and these months before it.' },
  ],
};

export const bigQueryConnector: Connector = {
  id: 'bigquery',
  name: 'Google Cloud billing export',
  description: 'Billing table in BigQuery',
  group: 'billing',
  program: false,
  local_auth: ['adc'],
  permissions: ['The schema of the table, through GET only', 'Two fixed SELECT queries, through POST, each with the query limit of the connection'],
  allowed_operations: [
    op('/bigquery/v2/projects/<p>/datasets/<d>/tables/<t>'),
    { method: 'POST', path: '/bigquery/v2/projects/<p>/queries' },
    op('/bigquery/v2/projects/<p>/queries/<job ID>'),
    { method: 'POST', path: '/token' },
  ],
  default_interval_hours: 24,
  max_interval_hours: 168,
  produces: ['billing'],
  policy_file: 'bigquery.md',
  available: true,
  fields: [
    {
      name: 'table',
      label: 'Table',
      type: 'text',
      default: '',
      help: 'project.dataset.table, for example billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9.',
      required: false,
      local_path: false,
    },
    { name: 'auth', label: 'Sign-in', type: 'select', default: 'adc', help: '', required: true, local_path: false, options: ['adc', 'key'] },
    { name: 'secret', label: 'Service account key', type: 'secret', help: '', required: false, local_path: false, when: { auth: ['key'] } },
    { ...history, name: 'query_limit_gb', label: 'Query limit', default: 100, min: 1, max: 10_000, help: 'BigQuery stops a query that would read more. The tool reads one month with one query.', required: true },
    { ...history, required: true },
  ],
};

// The connectors of a server with the billing connectors of milestone M8, in the order of the server.
// An enabled connection program. Its fields come from Info (section 5.11.6).
export const programConnector: Connector = {
  id: 'custom.cmdb',
  name: 'CMDB',
  description: 'Servers and volumes from the CMDB',
  permissions: ['The server list of the CMDB API'],
  allowed_operations: [],
  default_interval_hours: 24,
  max_interval_hours: 168,
  produces: ['inventory'],
  policy_file: '',
  group: 'program',
  program: true,
  local_auth: [],
  available: true,
  fields: [{ name: 'url', label: 'API address', type: 'url', default: 'https://cmdb.example.com', help: 'The address of the CMDB API.', required: true, local_path: false }],
};

export const billingConnectors = [...allConnectors, awsExportConnector, bigQueryConnector, awsCostApiConnector];

export function aBillingConnection(patch: Partial<Connection> = {}): Connection {
  return aConnection({
    id: 'b1',
    connector: 'aws_export',
    name: 'AWS billing',
    config: { bucket: 'my-billing', prefix: 'billing', export: 'ccd-focus', region: 'us-east-1', auth: 'access_key', profile: 'default', access_key_id: 'AKIAEXAMPLE', history_months: 3 },
    target: 's3://my-billing/billing/ccd-focus',
    watched_months: ['2026-07', '2026-08', '2026-09', '2026-10'],
    secret_set: true,
    secret_store: 'keychain',
    ...patch,
  });
}

export function aConnection(patch: Partial<Connection> = {}): Connection {
  return {
    id: 'c1',
    connector: 'prometheus',
    name: 'Prometheus',
    config: { url: 'http://127.0.0.1:9090', auth: 'none', username: '', ca_file: '', queries: prometheusConnector.fields[5]?.default },
    interval_hours: 24,
    ready: true,
    tested_at: '2026-11-07T09:00:00Z',
    test_result: [{ state: 'passed', text: 'Connected to Prometheus at 127.0.0.1:9090.' }],
    has_secret: true,
    created_at: '2026-11-01T09:00:00Z',
    secret_set: false,
    secret_store: 'none',
    target: '127.0.0.1:9090',
    available: true,
    ...patch,
  };
}

export function aFetch(patch: Partial<FetchRun> = {}): FetchRun {
  return {
    id: 'f1',
    job_id: 'job-f1',
    trigger: 'schedule',
    started_at: '2026-11-07T10:00:00Z',
    finished_at: '2026-11-07T10:02:00Z',
    status: 'succeeded',
    period_from: '2026-11-06T10:00:00Z',
    period_to: '2026-11-07T09:50:00Z',
    imports: [
      {
        id: 'imp-1',
        kind: 'metrics',
        source_name: 'prometheus-20261107T1000Z.metrics.csv.gz',
        state: 'committed',
        problems: [],
        rows_new: 86_400,
        rows_duplicate: 0,
        rows_conflict: 0,
        rows_rejected: 0,
      },
    ],
    rows: { metrics: 86_400 },
    notes: [],
    ...patch,
  };
}

// A connection with no stored test.
export function untested(patch: Partial<Connection> = {}): Connection {
  const connection: Connection = { ...aConnection(patch), ready: false };
  delete connection.tested_at;
  delete connection.test_result;
  return connection;
}

// The last fetch of a connection, with the fields of a fetch run.
export function lastFetch(patch: Partial<FetchRun>): FetchRun {
  return aFetch({ imports: [], rows: {}, ...patch });
}
