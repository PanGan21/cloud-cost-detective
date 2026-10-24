import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';

export interface FakeAI {
  // endpoint is the base URL to put in the AI settings.
  endpoint: string;
  // requests holds the body of each request, oldest first.
  requests: string[];
  // delayMs makes each answer slow. A test can change it at any time.
  delayMs: number;
  close: () => Promise<void>;
}

function completion(content: string) {
  return {
    id: 'chatcmpl-fake',
    object: 'chat.completion',
    model: 'fake-model',
    choices: [{ index: 0, finish_reason: 'stop', message: { role: 'assistant', content } }],
  };
}

function answer(fact: string, evidence: string) {
  return JSON.stringify({ facts: [{ text: fact, evidence: [evidence] }], possible_causes: [], unknowns: [], next_steps: [] });
}

// reply never calls a tool, so the capability test gives guided mode. It passes the JSON test, and it answers each
// question with one fact that cites the first evidence ID of the question.
function reply(body: string): string {
  const request = JSON.parse(body) as { tools?: unknown[]; messages?: { role: string; content: string }[] };
  if (request.tools !== undefined && request.tools.length > 0) return 'I cannot call tools.';
  if (body.includes('12.50 USD')) return answer('The test value is 12.50 USD.', 'E1');
  const question = (request.messages ?? []).filter((message) => message.role === 'user').at(-1)?.content ?? '';
  const id = /"(E\d+)"/.exec(question)?.[1] ?? 'E1';
  return answer('The cost changed. The evidence shows where.', id);
}

// startFakeAI starts a fake AI provider that is compatible with the OpenAI chat-completions format, on 127.0.0.1.
export async function startFakeAI(): Promise<FakeAI> {
  const fake: FakeAI = { endpoint: '', requests: [], delayMs: 0, close: () => Promise.resolve() };
  const server = createServer((request, response) => {
    const chunks: Buffer[] = [];
    request.on('data', (chunk: Buffer) => chunks.push(chunk));
    request.on('end', () => {
      const body = Buffer.concat(chunks).toString('utf8');
      fake.requests.push(body);
      if (request.method !== 'POST' || request.url !== '/v1/chat/completions') {
        response.writeHead(404, { 'Content-Type': 'application/json' }).end('{"error":{"message":"not found"}}');
        return;
      }
      setTimeout(() => {
        response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(completion(reply(body))));
      }, fake.delayMs);
    });
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  fake.endpoint = `http://127.0.0.1:${String((server.address() as AddressInfo).port)}/v1`;
  fake.close = () =>
    new Promise((done) => {
      server.closeAllConnections();
      server.close(() => done());
    });
  return fake;
}
