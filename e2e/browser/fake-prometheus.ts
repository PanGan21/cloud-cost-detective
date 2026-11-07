import { createServer, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';

export interface FakePrometheus {
  // address is the base URL for the connection, for example http://127.0.0.1:9090.
  address: string;
  close: () => Promise<void>;
}

// One series answers each expression. It has the alias labels of the three default queries.
const METRIC = { instance: 'node-1', Hostname: 'node-1' };
const VALUE = '40';

function answer(response: ServerResponse, resultType: string, result: unknown) {
  response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ status: 'success', data: { resultType, result } }));
}

// points gives one point each step from start to end, both included.
function points(start: number, end: number, step: number): [number, string][] {
  const out: [number, string][] = [];
  for (let time = start; time <= end; time += step) out.push([time, VALUE]);
  return out;
}

// startFakePrometheus starts a fake Prometheus HTTP API on 127.0.0.1, like internal/connectors/fakes/prometheus.go.
// GET /api/v1/query with "1" gives a scalar, and each other expression gives one series. GET /api/v1/query_range
// gives one point each step of the period.
export async function startFakePrometheus(): Promise<FakePrometheus> {
  const server = createServer((request, response) => {
    const url = new URL(request.url ?? '/', 'http://127.0.0.1');
    const query = url.searchParams;
    if (request.method !== 'GET') {
      response.writeHead(405).end();
    } else if (url.pathname === '/api/v1/query') {
      if (query.get('query') === '1') answer(response, 'scalar', [Date.now() / 1000, '1']);
      else answer(response, 'vector', [{ metric: METRIC, value: [Math.floor(Date.now() / 1000), VALUE] }]);
    } else if (url.pathname === '/api/v1/query_range') {
      const start = Number(query.get('start'));
      const end = Number(query.get('end'));
      const step = Number(query.get('step'));
      if (!Number.isFinite(start) || !Number.isFinite(end) || !(step > 0)) {
        response.writeHead(400, { 'Content-Type': 'application/json' }).end('{"status":"error","errorType":"bad_data"}');
        return;
      }
      answer(response, 'matrix', [{ metric: METRIC, values: points(start, end, step) }]);
    } else {
      response.writeHead(404).end();
    }
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  return {
    address: `http://127.0.0.1:${String((server.address() as AddressInfo).port)}`,
    close: () =>
      new Promise((done) => {
        server.closeAllConnections();
        server.close(() => {
          done();
        });
      }),
  };
}
