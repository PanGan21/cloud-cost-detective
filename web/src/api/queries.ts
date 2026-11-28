import { keepPreviousData, QueryClient, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useSyncExternalStore } from 'react';
import { ApiError } from './client.ts';
import { api } from './endpoints.ts';
import { isDoneStatus, isJobDone, type Connection, type FindingsQuery, type ReportRequest } from './types.ts';

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 30_000,
        refetchOnWindowFocus: false,
        // A Problem answer does not change on a retry. Only a network failure can, and one retry is enough.
        retry: (count, error) => count < 1 && error instanceof ApiError && error.kind === 'network',
      },
    },
  });
}

export const keys = {
  workspace: ['workspace'] as const,
  coverage: ['coverage'] as const,
  settings: ['settings'] as const,
  activeJobs: ['jobs', 'active'] as const,
  job: (jobId: string) => ['jobs', jobId] as const,
  imports: ['imports'] as const,
  import: (importId: string) => ['imports', importId] as const,
  mappings: ['mappings'] as const,
  views: ['views'] as const,
  allFindings: ['findings'] as const,
  findingLists: ['findings', 'list'] as const,
  findings: (query: FindingsQuery) => ['findings', 'list', query] as const,
  finding: (key: string) => ['findings', 'detail', key] as const,
  rules: ['rules'] as const,
  suppressions: ['suppressions'] as const,
  prices: ['prices'] as const,
  resources: ['resources'] as const,
  unlinkedAliases: ['resources', 'unlinked'] as const,
  identityLinks: ['resources', 'identity'] as const,
  patterns: ['resources', 'patterns'] as const,
  billingResources: (search: string) => ['resources', 'billing', search] as const,
  patternPreview: (pattern: unknown) => ['resources', 'preview', pattern] as const,
  analysisRuns: ['analysis-runs'] as const,
  reports: ['reports', 'list'] as const,
  reportPreview: (request: ReportRequest | undefined) => ['reports', 'preview', request] as const,
  analytics: (name: string, request: unknown) => ['analytics', name, request] as const,
  connectors: ['connectors'] as const,
  plugins: ['plugins'] as const,
  connections: ['connections'] as const,
  connection: (connectionId: string) => ['connections', connectionId] as const,
  connectionFetches: (connectionId: string, limit: number) => ['connections', connectionId, 'fetches', limit] as const,
  ai: ['ai'] as const,
  aiStatus: ['ai', 'status'] as const,
  aiSettings: ['ai', 'settings'] as const,
  aiConversations: ['ai', 'conversations'] as const,
  aiConversation: (conversationId: string) => ['ai', 'conversations', conversationId] as const,
  aiLog: ['ai', 'log'] as const,
  aiLogEntry: (entryId: string) => ['ai', 'log', entryId] as const,
};

// "network": the server does not answer. "expired": the server does not accept the access token.
export type ConnectionProblem = 'network' | 'expired';

export function connectionProblemOf(error: unknown): ConnectionProblem | undefined {
  if (!(error instanceof ApiError)) return undefined;
  if (error.kind === 'network') return 'network';
  return error.status === 401 ? 'expired' : undefined;
}

// An expired token stays expired. A network failure counts only while a screen still shows the failed query.
function findConnectionProblem(client: QueryClient): ConnectionProblem | undefined {
  let found: ConnectionProblem | undefined;
  for (const query of client.getQueryCache().getAll()) {
    if (query.state.status !== 'error') continue;
    const problem = connectionProblemOf(query.state.error);
    if (problem === 'expired') return problem;
    if (problem === 'network' && query.getObserversCount() > 0) found = problem;
  }
  return found;
}

// The app shows a connection problem once, so the screens do not repeat it in each section.
export function useConnectionProblem(): ConnectionProblem | undefined {
  const client = useQueryClient();
  const subscribe = useCallback((onChange: () => void) => client.getQueryCache().subscribe(onChange), [client]);
  return useSyncExternalStore(subscribe, () => findConnectionProblem(client));
}

// A second tab or a later visit sees new data: these queries are cheap, so they refetch on focus.
export function useWorkspace() {
  return useQuery({ queryKey: keys.workspace, queryFn: api.workspace, refetchOnWindowFocus: true });
}

export function useCoverage() {
  return useQuery({ queryKey: keys.coverage, queryFn: api.coverage, refetchOnWindowFocus: true });
}

export function useSettings() {
  return useQuery({ queryKey: keys.settings, queryFn: api.settings });
}

// Settings in another window can enable or disable the assistant, so the state refetches on focus.
export function useAiStatus(enabled = true) {
  return useQuery({ queryKey: keys.aiStatus, queryFn: api.aiStatus, enabled, refetchOnWindowFocus: true });
}

export function useAiSettings() {
  return useQuery({ queryKey: keys.aiSettings, queryFn: api.aiSettings });
}

export function useAiLog() {
  return useQuery({ queryKey: keys.aiLog, queryFn: api.aiLog });
}

export function useAiLogEntry(entryId: string | undefined) {
  return useQuery({
    queryKey: keys.aiLogEntry(entryId ?? ''),
    queryFn: () => api.aiLogEntry(entryId ?? ''),
    enabled: entryId !== undefined,
  });
}

export function useActiveJobs() {
  return useQuery({
    queryKey: keys.activeJobs,
    queryFn: () => api.jobs(['queued', 'running']),
    refetchInterval: 2000,
  });
}

export function useJob(jobId: string | undefined) {
  return useQuery({
    queryKey: keys.job(jobId ?? ''),
    queryFn: () => api.job(jobId ?? ''),
    enabled: jobId !== undefined,
    refetchInterval: (query) => (query.state.data !== undefined && isJobDone(query.state.data) ? false : 1000),
  });
}

export function useImports() {
  return useQuery({ queryKey: keys.imports, queryFn: api.imports });
}

// refetchOnWindowFocus shows the real state of an import that another tab changed.
export function useImport(importId: string | undefined, options: { refetchOnWindowFocus?: boolean | 'always' } = {}) {
  return useQuery({
    queryKey: keys.import(importId ?? ''),
    queryFn: () => api.import(importId ?? ''),
    enabled: importId !== undefined,
    refetchOnWindowFocus: options.refetchOnWindowFocus ?? false,
  });
}

export function useMappings() {
  return useQuery({ queryKey: keys.mappings, queryFn: api.mappings });
}

export function useViews() {
  return useQuery({ queryKey: keys.views, queryFn: api.views });
}

// The previous answer stays on screen while a new filter loads, so the list and its tabs do not jump.
// A focus always fetches again, also within the stale time, because another tab or the CLI can review or analyze.
export function useFindings(query: FindingsQuery) {
  return useQuery({
    queryKey: keys.findings(query),
    queryFn: () => api.findings(query),
    placeholderData: keepPreviousData,
    refetchOnWindowFocus: 'always',
  });
}

export function useFinding(key: string | undefined) {
  return useQuery({
    queryKey: keys.finding(key ?? ''),
    queryFn: () => api.finding(key ?? ''),
    enabled: key !== undefined,
    refetchOnWindowFocus: 'always',
  });
}

export function useRules() {
  return useQuery({ queryKey: keys.rules, queryFn: api.rules, refetchOnWindowFocus: 'always' });
}

export function useSuppressions() {
  return useQuery({ queryKey: keys.suppressions, queryFn: api.suppressions });
}

export function usePrices() {
  return useQuery({ queryKey: keys.prices, queryFn: api.prices });
}

export function useUnlinkedAliases() {
  return useQuery({ queryKey: keys.unlinkedAliases, queryFn: api.unlinkedAliases });
}

export function useIdentityLinks() {
  return useQuery({ queryKey: keys.identityLinks, queryFn: api.identityLinks });
}

export function usePatterns() {
  return useQuery({ queryKey: keys.patterns, queryFn: api.patterns });
}

const BILLING_RESOURCE_LIMIT = 20;

// The previous rows stay while a new search loads, so the list of the picker does not collapse.
export function useBillingResources(search: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.billingResources(search),
    queryFn: () => api.billingResources(search, BILLING_RESOURCE_LIMIT),
    enabled,
    placeholderData: keepPreviousData,
  });
}

export function useLatestAnalysisRun() {
  return useQuery({ queryKey: keys.analysisRuns, queryFn: () => api.analysisRuns(1), select: (list) => list.runs[0] });
}

const ANALYSIS_POLL_MS = 15_000;

// An analysis run that another tab, the CLI, or an import started changes the findings, and no job of this tab tells
// about it. A visible tab asks for the latest run every 15 s, and at once when the last active job ends. A new or newly
// finished run fetches the findings again. At the first answer, a run that finished after the findings came in also
// does: it can end between the two first fetches.
export function useNewAnalysisRuns(): void {
  const client = useQueryClient();
  const active = useActiveJobs().data?.jobs.length ?? 0;
  const busy = useRef(false);
  useEffect(() => {
    if (busy.current && active === 0) void client.invalidateQueries({ queryKey: keys.analysisRuns });
    busy.current = active > 0;
  }, [active, client]);
  const latest = useQuery({
    queryKey: keys.analysisRuns,
    queryFn: () => api.analysisRuns(1),
    select: (list) => {
      const run = list.runs[0];
      return run === undefined ? '' : `${String(run.id)}:${run.finished_at ?? ''}`;
    },
    refetchInterval: ANALYSIS_POLL_MS,
  }).data;
  const seen = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (latest === undefined) return;
    const known = seen.current;
    seen.current = latest;
    if (known === latest) return;
    if (known === undefined && !finishedAfterFindings(client, latest)) return;
    void client.invalidateQueries({ queryKey: keys.allFindings });
    void client.invalidateQueries({ queryKey: keys.rules });
    void client.invalidateQueries({ queryKey: keys.suppressions });
  }, [latest, client]);
}

// finishedAfterFindings reports whether the run of latest ("id:finished_at") finished after the newest findings answer.
function finishedAfterFindings(client: QueryClient, latest: string): boolean {
  const finished = Date.parse(latest.slice(latest.indexOf(':') + 1));
  if (Number.isNaN(finished)) return false;
  const fetched = Math.max(0, ...client.getQueryCache().findAll({ queryKey: keys.allFindings }).map((q) => q.state.dataUpdatedAt));
  return finished > fetched;
}

// The user can copy a plugin into the folder by hand, so the list refetches on focus (section 5.11.1).
export function usePlugins() {
  return useQuery({ queryKey: keys.plugins, queryFn: api.plugins, refetchOnWindowFocus: true });
}

export function useConnectors() {
  return useQuery({ queryKey: keys.connectors, queryFn: api.connectors });
}

const FETCH_POLL_MS = 2000;

// While a fetch waits or runs, the list asks again, so the result shows when the fetch ends. A ready connection with a
// schedule and no fetch gets its first fetch at once after its test (section 5.9.4), so the list also asks until that
// fetch shows. Another fetch that the schedule starts shows after the next request of the list, for example when the
// window gets focus.
function fetchRuns(list: readonly Connection[]): boolean {
  return list.some(
    (connection) =>
      (connection.last_fetch !== undefined && !isDoneStatus(connection.last_fetch.status)) ||
      (connection.last_fetch === undefined && connection.ready && connection.available && connection.interval_hours > 0),
  );
}

export function useConnections() {
  return useQuery({
    queryKey: keys.connections,
    queryFn: api.connections,
    refetchOnWindowFocus: true,
    refetchInterval: (query) => (query.state.data !== undefined && fetchRuns(query.state.data.connections) ? FETCH_POLL_MS : false),
  });
}

export function useConnection(connectionId: string | undefined) {
  return useQuery({
    queryKey: keys.connection(connectionId ?? ''),
    queryFn: () => api.connection(connectionId ?? ''),
    enabled: connectionId !== undefined,
    refetchOnWindowFocus: true,
    refetchInterval: (query) => (query.state.data !== undefined && fetchRuns([query.state.data]) ? FETCH_POLL_MS : false),
  });
}

// The previous rows stay while "Show more" loads, so the table does not collapse.
export function useConnectionFetches(connectionId: string | undefined, limit: number) {
  return useQuery({
    queryKey: keys.connectionFetches(connectionId ?? '', limit),
    queryFn: () => api.connectionFetches(connectionId ?? '', limit),
    enabled: connectionId !== undefined,
    placeholderData: keepPreviousData,
    refetchOnWindowFocus: true,
  });
}

export function useReports() {
  return useQuery({ queryKey: keys.reports, queryFn: api.reports });
}

// The previous preview stays on screen while a changed request loads, so the panel keeps its content.
// A request of undefined waits, and the previous preview stays.
export function useReportPreview(request: ReportRequest | undefined) {
  return useQuery({
    queryKey: keys.reportPreview(request),
    queryFn: () => {
      if (request === undefined) throw new Error('The report preview ran before its request was ready.');
      return api.previewReport(request);
    },
    enabled: request !== undefined,
    placeholderData: keepPreviousData,
  });
}

// Runs one analytics function. A request of undefined waits, for example until coverage gives the dates.
export function useAnalytics<Request, Response>(
  name: string,
  fetcher: (request: Request) => Promise<Response>,
  request: Request | undefined,
  // Keeps the previous answer on screen while a changed request loads, so the screen does not collapse.
  keepPrevious = false,
) {
  return useQuery({
    queryKey: keys.analytics(name, request),
    queryFn: () => {
      if (request === undefined) throw new Error(`The ${name} query ran before its request was ready.`);
      return fetcher(request);
    },
    enabled: request !== undefined,
    ...(keepPrevious && request !== undefined ? { placeholderData: keepPreviousData } : {}),
  });
}

// After a job changes data, every answer can be out of date. Job queries stay, because they poll.
export function useRefreshData(): () => Promise<void> {
  const client = useQueryClient();
  return useCallback(
    () => client.invalidateQueries({ predicate: (query) => query.queryKey[0] !== 'jobs' }),
    [client],
  );
}
