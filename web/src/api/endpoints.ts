import { API_BASE, ApiError, apiDownload, apiJson, apiNoContent, authHeaders, problemFromBody } from './client.ts';
import type {
  BreakdownRequest,
  BreakdownResponse,
  CommitRequest,
  CompareRequest,
  CompareResponse,
  ContributorsRequest,
  ContributorsResponse,
  Coverage,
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
  SavedView,
  SavedViewList,
  SavedViewRequest,
  SetMappingRequest,
  Settings,
  SummaryRequest,
  SummaryResponse,
  TrendRequest,
  TrendResponse,
  Workspace,
} from './types.ts';

const id = encodeURIComponent;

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

  views: () => apiJson<SavedViewList>('GET', '/views'),
  createView: (request: SavedViewRequest) => apiJson<SavedView>('POST', '/views', request),
  deleteView: (viewId: string) => apiNoContent('DELETE', `/views/${id(viewId)}`),

  settings: () => apiJson<Settings>('GET', '/settings'),
  updateSettings: (settings: Settings) => apiJson<Settings>('PUT', '/settings', settings),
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
