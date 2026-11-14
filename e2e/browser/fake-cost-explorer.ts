import { readFileSync } from 'node:fs';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

// The golden groups of the Go fake (internal/connectors/fakes/costexplorer.go), so both fakes give the same totals.
const here = dirname(fileURLToPath(import.meta.url));
const GROUPS = resolve(here, '..', '..', 'internal', 'connectors', 'fakes', 'testdata', 'costexplorer', 'groups.json');
export const COST_EXPLORER_TARGET = 'AWSInsightsIndexService.GetCostAndUsage';
const DAY_MS = 86_400_000;

interface Group {
  service: string;
  account: string;
  unblended: string;
  amortized: string;
  // These days of each month only. Absent means each day.
  days?: number[];
}

interface CostRequest {
  TimePeriod: { Start: string; End: string };
  GroupBy: unknown[];
}

function day(date: Date): string {
  return date.toISOString().slice(0, 10);
}

function sendJson(response: ServerResponse, status: number, body: unknown, errorType?: string) {
  response.writeHead(status, { 'Content-Type': 'application/x-amz-json-1.1', ...(errorType === undefined ? {} : { 'X-Amzn-ErrorType': errorType }) });
  response.end(JSON.stringify(body));
}

function answer(groups: Group[], input: CostRequest) {
  const results = [];
  for (let date = new Date(`${input.TimePeriod.Start}T00:00:00Z`); day(date) < input.TimePeriod.End; date = new Date(date.getTime() + DAY_MS)) {
    const dayGroups = groups
      .filter((group) => group.days === undefined || group.days.includes(date.getUTCDate()))
      .map((group) => ({
        Keys: [group.service, group.account],
        Metrics: { UnblendedCost: { Amount: group.unblended, Unit: 'USD' }, AmortizedCost: { Amount: group.amortized, Unit: 'USD' } },
      }));
    results.push({ TimePeriod: { Start: day(date), End: day(new Date(date.getTime() + DAY_MS)) }, Total: {}, Groups: dayGroups, Estimated: false });
  }
  return { GroupDefinitions: input.GroupBy, DimensionValueAttributes: [], ResultsByTime: results };
}

// A fake Cost Explorer for GetCostAndUsage in the JSON 1.1 protocol, with one page for each request (section 10.4,
// item 14). The caller sends only the requests with the header X-Amz-Target of GetCostAndUsage.
export function costExplorerHandler(): (request: IncomingMessage, response: ServerResponse) => void {
  const groups = JSON.parse(readFileSync(GROUPS, 'utf8')) as Group[];
  return (request, response) => {
    const chunks: Buffer[] = [];
    request.on('data', (chunk: Buffer) => chunks.push(chunk));
    request.on('end', () => {
      if (request.method !== 'POST') {
        sendJson(response, 400, { __type: 'UnknownOperationException', message: 'fake error' }, 'UnknownOperationException');
        return;
      }
      let input: CostRequest;
      try {
        input = JSON.parse(Buffer.concat(chunks).toString('utf8')) as CostRequest;
      } catch {
        sendJson(response, 400, { __type: 'ValidationException', message: 'fake error' }, 'ValidationException');
        return;
      }
      sendJson(response, 200, answer(groups, input));
    });
  };
}
