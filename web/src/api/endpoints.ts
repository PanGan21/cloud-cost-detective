import { API_BASE, ApiError, apiDownload, apiJson, apiNoContent, authHeaders, problemFromBody } from './client.ts';
import type {
  AiConversation,
  AiConversationList,
  AiLogEntry,
  AiLogList,
  AiModelTest,
  AiPreview,
  AiQuestion,
  AiSettings,
  AiSettingsResponse,
  AiStatus,
  AnalysisRunList,
  AssumptionResult,
  BillingResourceList,
  IdentityChange,
  IdentityLinkList,
  IdentityPattern,
  IdentityUpdate,
  InventoryRecordList,
  MetricDailyRequest,
  MetricDailyResponse,
  MetricSamplesRequest,
  MetricSamplesResponse,
  PatternList,
  PatternPreview,
  PatternUpdate,
  PluginDetail,
  PluginUpdate,
  PluginList,
  PluginRemoval,
  PriceChange,
  PriceList,
  UnlinkedAliasList,
  UserPriceRequest,
  BreakdownRequest,
  BreakdownResponse,
  CommitRequest,
  Connection,
  ConnectionList,
  ConnectionChange,
  ConnectionCreate,
  ConnectionTest,
  ConnectorList,
  ConnectorPolicy,
  ConnectorSetup,
  FetchList,
  CompareRequest,
  CompareResponse,
  ContributorsRequest,
  ContributorsResponse,
  Coverage,
  FindingDetail,
  FindingList,
  FindingsQuery,
  ImportDetail,
  ImportList,
  Job,
  JobAccepted,
  JobList,
  JobStatus,
  MappingProfileList,
  ReceiveResult,
  RecordsCSVRequest,
  RecordsRequest,
  RecordsResponse,
  Report,
  ReportList,
  ReportPreview,
  ReportRequest,
  ReviewRequest,
  ReviewResult,
  RuleList,
  RuleSettingsRequest,
  RuleUpdate,
  SavedView,
  SavedViewList,
  SavedViewRequest,
  SetMappingRequest,
  Settings,
  SettingsUpdate,
  SummaryRequest,
  SummaryResponse,
  Suppression,
  SuppressionList,
  TrendRequest,
  TrendResponse,
  Workspace,
} from './types.ts';

const id = encodeURIComponent;

function findingsPath(query: FindingsQuery): string {
  const params = new URLSearchParams();
  for (const [name, value] of Object.entries(query)) params.set(name, String(value));
  const text = params.toString();
  return text === '' ? '/findings' : `/findings?${text}`;
}

export const api = {
  workspace: () => apiJson<Workspace>('GET', '/workspace'),
  coverage: () => apiJson<Coverage>('GET', '/coverage'),

  jobs: (statuses: readonly JobStatus[]) =>
    apiJson<JobList>('GET', statuses.length > 0 ? `/jobs?status=${statuses.join(',')}` : '/jobs'),
  job: (jobId: string) => apiJson<Job>('GET', `/jobs/${id(jobId)}`),
  cancelJob: (jobId: string) => apiJson<Job>('POST', `/jobs/${id(jobId)}/cancel`),

  importFromPath: (path: string) => apiJson<ReceiveResult>('POST', '/imports/from-path', { path }),
  importSample: () => apiJson<JobAccepted>('POST', '/imports/sample'),
  imports: () => apiJson<ImportList>('GET', '/imports'),
  import: (importId: string) => apiJson<ImportDetail>('GET', `/imports/${id(importId)}`),
  setMapping: (importId: string, request: SetMappingRequest) =>
    apiJson<ImportDetail>('POST', `/imports/${id(importId)}/mapping`, request),
  validateImport: (importId: string) => apiJson<JobAccepted>('POST', `/imports/${id(importId)}/validate`),
  commitImport: (importId: string, request: CommitRequest) =>
    apiJson<JobAccepted>('POST', `/imports/${id(importId)}/commit`, request),
  cancelImport: (importId: string) => apiJson<ImportDetail>('POST', `/imports/${id(importId)}/cancel`),
  deleteImport: (importId: string) => apiJson<JobAccepted>('DELETE', `/imports/${id(importId)}`),
  downloadRejectedRows: (importId: string) =>
    apiDownload('GET', `/imports/${id(importId)}/rejected.csv`, 'rejected-rows.csv'),
  downloadChangedRows: (importId: string) =>
    apiDownload('GET', `/imports/${id(importId)}/changed.csv`, 'changed-rows.csv'),

  mappings: () => apiJson<MappingProfileList>('GET', '/mappings'),

  summary: (request: SummaryRequest) => apiJson<SummaryResponse>('POST', '/query/summary', request),
  breakdown: (request: BreakdownRequest) => apiJson<BreakdownResponse>('POST', '/query/breakdown', request),
  trend: (request: TrendRequest) => apiJson<TrendResponse>('POST', '/query/trend', request),
  compare: (request: CompareRequest) => apiJson<CompareResponse>('POST', '/query/compare', request),
  contributors: (request: ContributorsRequest) =>
    apiJson<ContributorsResponse>('POST', '/query/contributors', request),
  records: (request: RecordsRequest) => apiJson<RecordsResponse>('POST', '/query/records', request),
  downloadRecords: (request: RecordsCSVRequest) =>
    apiDownload('POST', '/query/records.csv', 'cost-records.csv', request),
  metricDaily: (request: MetricDailyRequest) => apiJson<MetricDailyResponse>('POST', '/query/metric-daily', request),
  metricSamples: (request: MetricSamplesRequest) => apiJson<MetricSamplesResponse>('POST', '/query/metric-samples', request),
  downloadMetricSamples: (request: MetricSamplesRequest) =>
    apiDownload('POST', '/query/metric-samples.csv', 'metric-samples.csv', request),
  inventoryRecords: (resource: string) => apiJson<InventoryRecordList>('POST', '/query/inventory-records', { resource }),

  views: () => apiJson<SavedViewList>('GET', '/views'),
  createView: (request: SavedViewRequest) => apiJson<SavedView>('POST', '/views', request),
  updateView: (viewId: string, request: SavedViewRequest) => apiJson<SavedView>('PUT', `/views/${id(viewId)}`, request),
  deleteView: (viewId: string) => apiNoContent('DELETE', `/views/${id(viewId)}`),

  analysisRuns: (limit: number) => apiJson<AnalysisRunList>('GET', `/analysis-runs?limit=${String(limit)}`),
  startAnalysisRun: () => apiJson<JobAccepted>('POST', '/analysis-runs'),
  rules: () => apiJson<RuleList>('GET', '/rules'),
  updateRule: (ruleId: string, request: RuleSettingsRequest) =>
    apiJson<RuleUpdate>('PUT', `/rules/${id(ruleId)}/params`, request),

  findings: (query: FindingsQuery) => apiJson<FindingList>('GET', findingsPath(query)),
  finding: (key: string) => apiJson<FindingDetail>('GET', `/findings/${id(key)}`),
  reviewFinding: (key: string, request: ReviewRequest) =>
    apiJson<ReviewResult>('POST', `/findings/${id(key)}/review`, request),
  undoReview: (key: string, eventId: string) =>
    apiJson<FindingDetail>('DELETE', `/findings/${id(key)}/review/${id(eventId)}`),
  setAssumption: (key: string, assumptionId: string, value: string) =>
    apiJson<AssumptionResult>('PUT', `/findings/${id(key)}/assumptions/${id(assumptionId)}`, { value }),
  resetAssumption: (key: string, assumptionId: string) =>
    apiJson<AssumptionResult>('DELETE', `/findings/${id(key)}/assumptions/${id(assumptionId)}`),

  unlinkedAliases: () => apiJson<UnlinkedAliasList>('GET', '/resources/unlinked'),
  identityLinks: () => apiJson<IdentityLinkList>('GET', '/resources/identity'),
  updateIdentity: (changes: IdentityChange[]) => apiJson<IdentityUpdate>('PUT', '/resources/identity', { changes }),
  billingResources: (search: string, limit: number) =>
    apiJson<BillingResourceList>('GET', `/resources/billing?${new URLSearchParams({ search, limit: String(limit) }).toString()}`),
  patterns: () => apiJson<PatternList>('GET', '/resources/patterns'),
  updatePatterns: (patterns: IdentityPattern[]) => apiJson<PatternUpdate>('PUT', '/resources/patterns', { patterns }),
  previewPattern: (pattern: IdentityPattern) => apiJson<PatternPreview>('POST', '/resources/patterns/preview', pattern),

  prices: () => apiJson<PriceList>('GET', '/prices'),
  createPrice: (request: UserPriceRequest) => apiJson<PriceChange>('POST', '/prices', request),
  updatePrice: (priceId: string, request: UserPriceRequest) => apiJson<PriceChange>('PUT', `/prices/${id(priceId)}`, request),
  deletePrice: (priceId: string) => apiJson<PriceChange>('DELETE', `/prices/${id(priceId)}`),

  suppressions: () => apiJson<SuppressionList>('GET', '/suppressions'),
  deleteSuppression: (suppressionId: string) => apiNoContent('DELETE', `/suppressions/${id(suppressionId)}`),
  restoreSuppression: (suppressionId: string) => apiJson<Suppression>('POST', `/suppressions/${id(suppressionId)}/restore`),

  reports: () => apiJson<ReportList>('GET', '/reports'),
  createReport: (request: ReportRequest) => apiJson<Report>('POST', '/reports', request),
  previewReport: (request: ReportRequest) => apiJson<ReportPreview>('POST', '/reports/preview', request),
  downloadReport: (report: Report) => apiDownload('GET', `/reports/${id(report.id)}/download`, report.file_name),
  deleteReport: (reportId: string) => apiNoContent('DELETE', `/reports/${id(reportId)}`),
  restoreReport: (reportId: string) => apiJson<Report>('POST', `/reports/${id(reportId)}/restore`),

  aiStatus: () => apiJson<AiStatus>('GET', '/ai/status'),
  aiSettings: () => apiJson<AiSettingsResponse>('GET', '/ai/settings'),
  updateAiSettings: (settings: AiSettings) => apiJson<AiSettingsResponse>('PUT', '/ai/settings', settings),
  setAiKey: (key: string) => apiJson<AiSettingsResponse>('PUT', '/ai/key', { key }),
  deleteAiKey: () => apiJson<AiSettingsResponse>('DELETE', '/ai/key'),
  testAiProvider: () => apiJson<AiModelTest>('POST', '/ai/provider/test'),
  previewAiQuestion: (question: AiQuestion) => apiJson<AiPreview>('POST', '/ai/preview', question),
  aiConversations: () => apiJson<AiConversationList>('GET', '/ai/conversations'),
  aiConversation: (conversationId: string) => apiJson<AiConversation>('GET', `/ai/conversations/${id(conversationId)}`),
  createAiConversation: () => apiJson<AiConversation>('POST', '/ai/conversations'),
  askAi: (conversationId: string, question: AiQuestion) =>
    apiJson<JobAccepted>('POST', `/ai/conversations/${id(conversationId)}/ask`, question),
  aiLog: () => apiJson<AiLogList>('GET', '/ai/log'),
  aiLogEntry: (entryId: string) => apiJson<AiLogEntry>('GET', `/ai/log/${id(entryId)}`),
  deleteAiLog: () => apiNoContent('DELETE', '/ai/log'),
  restoreAiLog: () => apiJson<AiLogList>('POST', '/ai/log/restore'),

  connectors: () => apiJson<ConnectorList>('GET', '/connectors'),
  connectorPolicy: (connectorId: string) => apiJson<ConnectorPolicy>('GET', `/connectors/${id(connectorId)}/policy`),
  connectorSetup: (connectorId: string, config: Record<string, unknown>) =>
    apiJson<ConnectorSetup>('POST', `/connectors/${id(connectorId)}/setup`, { config }),
  connections: () => apiJson<ConnectionList>('GET', '/connections'),
  connection: (connectionId: string) => apiJson<Connection>('GET', `/connections/${id(connectionId)}`),
  createConnection: (request: ConnectionCreate) => apiJson<Connection>('POST', '/connections', request),
  updateConnection: (connectionId: string, request: ConnectionChange) =>
    apiJson<Connection>('PUT', `/connections/${id(connectionId)}`, request),
  deleteConnection: (connectionId: string) => apiNoContent('DELETE', `/connections/${id(connectionId)}`),
  restoreConnection: (connectionId: string) => apiJson<Connection>('POST', `/connections/${id(connectionId)}/restore`),
  setConnectionSecret: (connectionId: string, secret: string) =>
    apiJson<Connection>('PUT', `/connections/${id(connectionId)}/secret`, { secret }),
  testConnection: (connectionId: string) => apiJson<ConnectionTest>('POST', `/connections/${id(connectionId)}/test`),
  fetchConnection: (connectionId: string) => apiJson<JobAccepted>('POST', `/connections/${id(connectionId)}/fetch`),
  connectionFetches: (connectionId: string, limit: number) =>
    apiJson<FetchList>('GET', `/connections/${id(connectionId)}/fetches?limit=${String(limit)}`),

  plugins: () => apiJson<PluginList>('GET', '/plugins'),
  plugin: (name: string) => apiJson<PluginDetail>('GET', `/plugins/${id(name)}`),
  enablePlugin: (name: string, sha256: string) => apiJson<PluginUpdate>('PUT', `/plugins/${id(name)}`, { enabled: true, sha256 }),
  disablePlugin: (name: string) => apiJson<PluginUpdate>('PUT', `/plugins/${id(name)}`, { enabled: false }),
  removePlugin: (name: string) => apiJson<PluginRemoval>('DELETE', `/plugins/${id(name)}`),

  settings: () => apiJson<Settings>('GET', '/settings'),
  updateSettings: (settings: Settings) => apiJson<SettingsUpdate>('PUT', '/settings', settings),
};

// XMLHttpRequest reports upload progress, which fetch does not.
export function uploadImport(file: File, onProgress: (fraction: number) => void): Promise<ReceiveResult> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    request.open('POST', `${API_BASE}/imports`);
    for (const [name, value] of Object.entries(authHeaders())) {
      request.setRequestHeader(name, value);
    }
    request.setRequestHeader('Accept', 'application/json');
    request.upload.addEventListener('progress', (event) => {
      if (event.lengthComputable) onProgress(event.loaded / event.total);
    });
    request.addEventListener('load', () => {
      if (request.status >= 200 && request.status < 300) {
        try {
          resolve(JSON.parse(request.responseText) as ReceiveResult);
        } catch {
          reject(new ApiError('unreadable', request.status));
        }
        return;
      }
      reject(problemFromBody(request.status, request.responseText));
    });
    request.addEventListener('error', () => {
      reject(new ApiError('network', 0));
    });
    const form = new FormData();
    form.append('file', file, file.name);
    request.send(form);
  });
}
