import { createHash } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { gunzipSync, gzipSync } from 'node:zlib';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

// The golden objects of the Go fake (internal/connectors/fakes/s3.go), so both fakes serve the same exports.
const here = dirname(fileURLToPath(import.meta.url));
export const S3_BUCKET = 'my-billing';
const ROOT = resolve(here, '..', '..', 'internal', 'connectors', 'fakes', 'testdata', 's3', S3_BUCKET);
// The golden FOCUS export has the months July to October 2026.
const FOCUS_PREFIX = 'billing/ccd-focus/';
export const GOLDEN_LAST_MONTH = '2026-10';
// AWS wrote the golden files on November 2, 2026 at 03:00, and the manifest of a month 5 minutes after its data files.
const MANIFEST_DELAY_MS = 5 * 60_000;
const GOLDEN_MONTH = /\b20\d\d-\d\d\b/g;

interface S3Object {
  body: Buffer;
  etag: string;
  modified: Date;
}

function walk(folder: string): string[] {
  return readdirSync(folder, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory() ? walk(join(folder, entry.name)) : [join(folder, entry.name)],
  );
}

// moveMonth("2026-09", 2) gives "2026-11".
export function moveMonth(month: string, shift: number): string {
  const [year = 0, number = 1] = month.split('-').map(Number);
  return new Date(Date.UTC(year, number - 1 + shift, 1)).toISOString().slice(0, 7);
}

function moveText(text: string, shift: number): string {
  return text.replaceAll(GOLDEN_MONTH, (month) => moveMonth(month, shift));
}

// The months in the keys, the manifests, and the data files of the FOCUS export move together. The golden days are 1
// to 6, so each day is also in the moved month.
function moveObject(key: string, body: Buffer, shift: number): { key: string; body: Buffer } {
  if (shift === 0 || !key.startsWith(FOCUS_PREFIX)) return { key, body };
  const text = key.endsWith('.gz') ? gunzipSync(body).toString('utf8') : body.toString('utf8');
  const moved = Buffer.from(moveText(text, shift));
  return { key: moveText(key, shift), body: key.endsWith('.gz') ? gzipSync(moved) : moved };
}

function loadObjects(shift: number): Map<string, S3Object> {
  const dataModified = new Date(Date.UTC(2026, 10 + shift, 2, 3));
  const objects = new Map<string, S3Object>();
  for (const file of walk(ROOT)) {
    const { key, body } = moveObject(relative(ROOT, file).split('\\').join('/'), readFileSync(file), shift);
    objects.set(key, {
      body,
      etag: `"${createHash('md5').update(body).digest('hex')}"`,
      modified: key.endsWith('Manifest.json') ? new Date(dataModified.getTime() + MANIFEST_DELAY_MS) : dataModified,
    });
  }
  return objects;
}

function xmlText(text: string): string {
  return text.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;');
}

function sendXml(response: ServerResponse, status: number, body: string) {
  response.writeHead(status, { 'Content-Type': 'application/xml' });
  response.end(`<?xml version="1.0" encoding="UTF-8"?>\n${body}`);
}

function sendError(response: ServerResponse, status: number, code: string) {
  sendXml(response, status, `<Error><Code>${code}</Code><Message>fake error</Message><RequestId>FAKE</RequestId></Error>`);
}

// ListObjectsV2 with a prefix, a delimiter, and pages of 1,000 entries.
function list(objects: Map<string, S3Object>, query: URLSearchParams, response: ServerResponse) {
  const prefix = query.get('prefix') ?? '';
  const delimiter = query.get('delimiter') ?? '';
  const prefixes = new Set<string>();
  const keys: string[] = [];
  for (const key of objects.keys()) {
    if (!key.startsWith(prefix)) continue;
    const at = delimiter === '' ? -1 : key.indexOf(delimiter, prefix.length);
    if (at >= 0) prefixes.add(key.slice(0, at + delimiter.length));
    else keys.push(key);
  }
  const entries = [...keys.map((name) => ({ name, object: true })), ...[...prefixes].map((name) => ({ name, object: false }))].sort((a, b) =>
    a.name < b.name ? -1 : a.name > b.name ? 1 : 0,
  );
  const pageSize = Math.min(1000, Number.parseInt(query.get('max-keys') ?? '1000', 10) || 1000);
  const start = Math.min(Number.parseInt(query.get('continuation-token') ?? '0', 10) || 0, entries.length);
  const end = Math.min(start + pageSize, entries.length);
  const parts = entries.slice(start, end).map((entry) => {
    if (!entry.object) return `<CommonPrefixes><Prefix>${xmlText(entry.name)}</Prefix></CommonPrefixes>`;
    const object = objects.get(entry.name) as S3Object;
    return `<Contents><Key>${xmlText(entry.name)}</Key><LastModified>${object.modified.toISOString()}</LastModified><ETag>${xmlText(object.etag)}</ETag><Size>${String(object.body.length)}</Size><StorageClass>STANDARD</StorageClass></Contents>`;
  });
  const next = end < entries.length ? `<NextContinuationToken>${String(end)}</NextContinuationToken>` : '';
  sendXml(
    response,
    200,
    `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>${S3_BUCKET}</Name><Prefix>${xmlText(prefix)}</Prefix><MaxKeys>${String(pageSize)}</MaxKeys><KeyCount>${String(end - start)}</KeyCount><IsTruncated>${String(end < entries.length)}</IsTruncated>${next}${parts.join('')}</ListBucketResult>`,
  );
}

function get(objects: Map<string, S3Object>, key: string, request: IncomingMessage, response: ServerResponse) {
  const object = objects.get(key);
  if (object === undefined) {
    sendError(response, 404, 'NoSuchKey');
    return;
  }
  const ifMatch = request.headers['if-match'];
  if (ifMatch !== undefined && ifMatch !== object.etag) {
    sendError(response, 412, 'PreconditionFailed');
    return;
  }
  response.writeHead(200, {
    ETag: object.etag,
    'Last-Modified': object.modified.toUTCString(),
    'Content-Length': String(object.body.length),
    'Content-Type': 'application/octet-stream',
  });
  response.end(object.body);
}

// A fake S3 in the path style for ListObjectsV2 and GetObject (section 10.4, item 11). Each other request gets 405.
// The months of the FOCUS export move by shift months, so that a test can put them before the current month.
export function s3Handler(shift: number): (request: IncomingMessage, response: ServerResponse) => void {
  const objects = loadObjects(shift);
  return (request, response) => {
    const url = new URL(request.url ?? '/', 'http://fake');
    const bucket = `/${S3_BUCKET}`;
    if (url.pathname !== bucket && !url.pathname.startsWith(`${bucket}/`)) {
      sendError(response, 404, 'NoSuchBucket');
      return;
    }
    const key = decodeURIComponent(url.pathname.slice(bucket.length + 1));
    if (request.method === 'GET' && key === '' && url.searchParams.get('list-type') === '2') list(objects, url.searchParams, response);
    else if (request.method === 'GET' && key !== '') get(objects, key, request, response);
    else sendError(response, 405, 'MethodNotAllowed');
  };
}
