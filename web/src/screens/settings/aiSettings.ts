import type { MessageId } from '../../i18n/messages.ts';

export interface AiDraft {
  endpoint: string;
  model: string;
  // A new API key. The API never returns the stored key, so the field starts empty.
  key: string;
  shareAccountIds: boolean;
  shareResourceIds: boolean;
  tagKeys: string;
  askBeforeNewProvider: boolean;
}

export interface AiProblems {
  endpoint?: MessageId;
  model?: MessageId;
  tags?: MessageId;
}

export const AI_FIELD_ORDER = ['endpoint', 'model', 'tags'] as const;
const MAX_TAG_KEYS = 50;
const MAX_TAG_KEY_LENGTH = 128;

// A local endpoint has a loopback address or localhost as its host (section 1). Each other endpoint is hosted.
export function isLocalEndpoint(endpoint: string): boolean {
  let host: string;
  try {
    host = new URL(endpoint.trim()).hostname;
  } catch {
    return false;
  }
  return host === 'localhost' || host === '[::1]' || /^127(\.\d{1,3}){3}$/.test(host);
}

// The host and port of an address, or the text itself when it is not an address.
export function hostOf(endpoint: string): string {
  try {
    return new URL(endpoint.trim()).host;
  } catch {
    return endpoint.trim();
  }
}

// The keys of the tag key field. A comma or a semicolon separates them.
export function tagKeysOf(text: string): string[] {
  const keys = text
    .split(/[,;]/)
    .map((key) => key.trim())
    .filter((key) => key !== '');
  return [...new Set(keys)];
}

// The same checks as the server, so that a press on Save with an invalid field saves nothing (section 13.5.10).
export function aiProblems(draft: AiDraft): AiProblems {
  const problems: AiProblems = {};
  const endpoint = draft.endpoint.trim();
  let url: URL | undefined;
  try {
    url = new URL(endpoint);
  } catch {
    url = undefined;
  }
  if (endpoint === '') problems.endpoint = 'settings.ai.error.endpointEmpty';
  else if (url === undefined || (url.protocol !== 'http:' && url.protocol !== 'https:')) problems.endpoint = 'settings.ai.error.endpoint';
  // The settings are stored as plain data, so the address must not hold a secret (section 5.8.1).
  else if (url.username !== '' || url.password !== '' || url.search !== '' || url.hash !== '') problems.endpoint = 'settings.ai.error.secret';
  else if (url.protocol === 'http:' && !isLocalEndpoint(endpoint)) problems.endpoint = 'settings.ai.error.https';
  if (draft.model.trim() === '') problems.model = 'settings.ai.error.model';
  const tags = tagKeysOf(draft.tagKeys);
  if (tags.length > MAX_TAG_KEYS) problems.tags = 'settings.ai.error.tags';
  else if (tags.some((key) => /\s/.test(key))) problems.tags = 'settings.ai.error.tagSpace';
  else if (tags.some((key) => Array.from(key).length > MAX_TAG_KEY_LENGTH)) problems.tags = 'settings.ai.error.tagLength';
  return problems;
}

// A field shows its error after the user changed it, or after the first press on Save. A first visit shows no errors.
export function shownProblems(all: AiProblems, touched: ReadonlySet<keyof AiProblems>, submitted: boolean): AiProblems {
  const shown: AiProblems = {};
  for (const field of AI_FIELD_ORDER) {
    const problem = all[field];
    if (problem !== undefined && (submitted || touched.has(field))) shown[field] = problem;
  }
  return shown;
}

const KIB = 1024;
const MIB = 1_048_576;

// A size in KB or MB for the AI log line, with one decimal in MB.
export function sizeParts(bytes: number): { value: string; unit: 'KB' | 'MB' } {
  if (bytes < MIB) return { value: String(Math.ceil(bytes / KIB)), unit: 'KB' };
  return { value: String(Math.round((bytes / MIB) * 10) / 10), unit: 'MB' };
}
