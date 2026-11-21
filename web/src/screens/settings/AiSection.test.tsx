import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { AiModelTest, AiSettings } from '../../api/types.ts';
import { aiSettings } from '../../test/ai.ts';
import { spikeRule } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { aiProblems, isLocalEndpoint, sizeParts } from './aiSettings.ts';
import { SettingsScreen } from './SettingsScreen.tsx';

const TOOL_TEST: AiModelTest = {
  mode: 'tool',
  json_method: 'response_format',
  tested_at: '2026-10-24T09:00:00Z',
  json_test: { passed: true },
  tool_test: { passed: true },
};

beforeEach(() => {
  vi.spyOn(api, 'settings').mockResolvedValue({
    number_format: 'system',
    reporting_time_zone: 'UTC',
    settle_window_days: 2,
    theme: 'system',
    upload_limit_bytes: 2_147_483_648,
    lookback_window_days: 90,
  });
  vi.spyOn(api, 'workspace').mockResolvedValue({ name: 'demo', path: '/tmp/demo', version: '0.4.0', empty: false, local_path_imports: false });
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  vi.spyOn(api, 'suppressions').mockResolvedValue({ suppressions: [] });
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [] });
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: [] });
  vi.spyOn(api, 'plugins').mockResolvedValue({ folder: '/tmp/plugins', plugins: [], problems: [] });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
  vi.spyOn(api, 'aiSettings').mockResolvedValue(aiSettings());
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 12, size_bytes: 348_160 });
  vi.spyOn(api, 'aiStatus').mockReturnValue(new Promise(() => undefined));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

async function section() {
  renderWithApp(<SettingsScreen />, { path: '/settings' });
  return within(await screen.findByRole('region', { name: 'AI assistant' }));
}

test('the AI assistant is the first section and starts off with the local defaults', async () => {
  const ai = await section();
  const headings = screen.getAllByRole('heading', { level: 2 }).map((heading) => heading.textContent);
  expect(headings[0]).toBe('AI assistant');
  expect(screen.getAllByRole('link')[0]?.textContent).toBe('AI assistant');
  expect(ai.getByRole<HTMLInputElement>('radio', { name: 'On this computer' }).checked).toBe(true);
  expect(ai.getByLabelText<HTMLInputElement>('Address').value).toBe('http://127.0.0.1:11434/v1');
  expect(ai.getByRole<HTMLInputElement>('checkbox', { name: 'Share account IDs' }).checked).toBe(false);
  expect(ai.getByRole<HTMLInputElement>('checkbox', { name: 'Ask before each new AI provider' }).checked).toBe(true);
  expect(ai.getByLabelText<HTMLInputElement>('Tag keys to share').value).toBe('env, environment, team, project, app, application');
  expect(ai.getByText('Not tested yet. Save and test the model to use it.')).toBeDefined();
  expect(ai.getByText('12 entries, 340 KB.')).toBeDefined();
  expect(ai.getByRole('link', { name: 'View AI log' }).getAttribute('href')).toBe('/settings/ai-log');
});

test('Turn on is possible only after a test passed', async () => {
  const update = vi.spyOn(api, 'updateAiSettings');
  const ai = await section();
  const toggle = ai.getByRole<HTMLInputElement>('checkbox', { name: 'AI assistant Off' });
  expect(toggle.getAttribute('aria-disabled')).toBe('true');
  expect(ai.getByText('Test the model first. Then you can enable the AI assistant.')).toBeDefined();
  await userEvent.click(toggle);
  expect(update).not.toHaveBeenCalled();
  expect(toggle.checked).toBe(false);
});

test('after a passed test, the switch turns the assistant on at once', async () => {
  vi.spyOn(api, 'aiSettings').mockResolvedValue(aiSettings({ model: 'llama3.1:8b', test: TOOL_TEST }));
  const update = vi.spyOn(api, 'updateAiSettings').mockImplementation((settings: AiSettings) =>
    Promise.resolve(aiSettings({ ...settings, test: TOOL_TEST })),
  );
  const ai = await section();
  expect(ai.getByText('The model can get data itself.')).toBeDefined();
  await userEvent.click(ai.getByRole('checkbox', { name: 'AI assistant Off' }));
  expect(update).toHaveBeenCalledWith(expect.objectContaining({ enabled: true, model: 'llama3.1:8b' }));
  expect(await ai.findByRole('checkbox', { name: 'AI assistant On' })).toBeDefined();
});

test('an invalid save saves nothing, focuses the first invalid field, and says why', async () => {
  const update = vi.spyOn(api, 'updateAiSettings');
  const ai = await section();
  const endpoint = ai.getByLabelText('Address');
  await userEvent.clear(endpoint);
  await userEvent.type(endpoint, 'http://api.example.com/v1');
  const error = ai.getByText(/Use an address that starts with https/);
  expect(endpoint.getAttribute('aria-describedby')).toBe(error.id);
  await userEvent.click(ai.getByRole('button', { name: 'Save and test model' }));
  expect(update).not.toHaveBeenCalled();
  expect(document.activeElement).toBe(endpoint);
  expect(await screen.findByText(/^Not saved\. Use an address that starts with https/)).toBeDefined();
});

test('Save and test model saves the settings and the key, runs the test, and shows the result', async () => {
  const update = vi.spyOn(api, 'updateAiSettings').mockImplementation((settings: AiSettings) => Promise.resolve(aiSettings(settings)));
  const key = vi.spyOn(api, 'setAiKey').mockImplementation(() =>
    Promise.resolve(aiSettings({ endpoint: 'https://api.openai.com/v1', model: 'gpt-small', api_key_set: true, api_key_store: 'keychain' })),
  );
  const guided: AiModelTest = { ...TOOL_TEST, mode: 'guided', tool_test: { passed: false, reason: 'The model called no tool.' } };
  const run = vi.spyOn(api, 'testAiProvider').mockResolvedValue(guided);
  const ai = await section();
  await userEvent.click(ai.getByRole('radio', { name: 'Hosted' }));
  expect(ai.getByLabelText<HTMLInputElement>('Address').value).toBe('https://api.openai.com/v1');
  await userEvent.type(ai.getByLabelText('Model'), 'gpt-small');
  const keyField = ai.getByLabelText<HTMLInputElement>('API key');
  expect(keyField.type).toBe('password');
  await userEvent.type(keyField, 'sk-secret');
  await userEvent.clear(ai.getByLabelText('Tag keys to share'));
  await userEvent.type(ai.getByLabelText('Tag keys to share'), 'team, env, team');
  await userEvent.click(ai.getByRole('button', { name: 'Save and test model' }));
  await waitFor(() => {
    expect(run).toHaveBeenCalled();
  });
  expect(update).toHaveBeenCalledWith(
    expect.objectContaining({ enabled: false, endpoint: 'https://api.openai.com/v1', model: 'gpt-small', tag_keys: ['team', 'env'] }),
  );
  expect(key).toHaveBeenCalledWith('sk-secret');
  expect(await ai.findByText('The tool gives the model the data for each question.')).toBeDefined();
  // The key is write-only: the field empties, and the section says where the key is.
  expect(keyField.value).toBe('');
  expect(ai.getByText('The system keychain stores the key.')).toBeDefined();
  expect(ai.getByRole('checkbox', { name: 'AI assistant Off' }).getAttribute('aria-disabled')).toBe('false');
});

test('a stored key can be removed, and a key from the environment has no field', async () => {
  vi.spyOn(api, 'aiSettings').mockResolvedValue(aiSettings({ api_key_set: true, api_key_store: 'file' }));
  const remove = vi.spyOn(api, 'deleteAiKey').mockResolvedValue(aiSettings());
  const ai = await section();
  expect(ai.getByText('A file on this computer stores the key.')).toBeDefined();
  await userEvent.click(ai.getByRole('button', { name: 'Remove key' }));
  expect(remove).toHaveBeenCalled();
  expect(await ai.findByText('Most models on this computer need no key.')).toBeDefined();
  expect(ai.queryByRole('button', { name: 'Remove key' })).toBeNull();
  cleanup();

  vi.spyOn(api, 'aiSettings').mockResolvedValue(aiSettings({ api_key_set: true, api_key_store: 'env' }));
  const env = await section();
  expect(env.getByText('The environment variable CCD_SECRET_AI_API_KEY sets the key. Change it there.')).toBeDefined();
  expect(env.queryByLabelText('API key')).toBeNull();
  expect(env.queryByRole('button', { name: 'Remove key' })).toBeNull();
});

test('a change that is not saved asks before the user leaves', async () => {
  const ai = await section();
  await userEvent.type(ai.getByLabelText('Model'), 'qwen');
  await userEvent.click(ai.getByRole('link', { name: 'View AI log' }));
  expect(await screen.findByRole('dialog', { name: 'Leave without saving?' })).toBeDefined();
});

test('Delete AI log deletes at once, and Undo brings the log back', async () => {
  const remove = vi.spyOn(api, 'deleteAiLog').mockResolvedValue();
  const restore = vi.spyOn(api, 'restoreAiLog').mockResolvedValue({ entries: [], count: 12, size_bytes: 348_160 });
  const ai = await section();
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 0, size_bytes: 0 });
  await userEvent.click(ai.getByRole('button', { name: 'Delete AI log' }));
  expect(remove).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(await ai.findByText('No entries.')).toBeDefined();
  expect(screen.getByText('Deleted the AI log and all conversations.')).toBeDefined();
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 12, size_bytes: 348_160 });
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(restore).toHaveBeenCalledTimes(1);
  expect(await ai.findByText('12 entries, 340 KB.')).toBeDefined();
  expect(await screen.findByText('Restored the AI log.')).toBeDefined();
  expect(document.activeElement?.textContent).toBe('AI log');
});

test('a delete while a question runs shows why', async () => {
  vi.spyOn(api, 'deleteAiLog').mockRejectedValue(
    new ApiError('problem', 409, { type: 'about:blank', title: 'Conflict', status: 409, detail: 'A question runs.', fix: 'Wait for the answer.' }),
  );
  const ai = await section();
  await userEvent.click(ai.getByRole('button', { name: 'Delete AI log' }));
  expect(await ai.findByText('A question runs.')).toBeDefined();
  expect(ai.getByText('Wait for the answer.')).toBeDefined();
  expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
});

test('a first visit shows no field errors, only the help text', async () => {
  const ai = await section();
  const model = ai.getByLabelText('Model');
  expect(model.getAttribute('aria-invalid')).toBe('false');
  expect(ai.queryByText('Enter the model name, for example llama3.1:8b.')).toBeNull();
  expect(ai.getByText('The model name, for example llama3.1:8b.')).toBeDefined();
  await userEvent.click(ai.getByRole('button', { name: 'Save and test model' }));
  expect(model.getAttribute('aria-invalid')).toBe('true');
  expect(ai.getByText('Enter the model name, for example llama3.1:8b.')).toBeDefined();
  expect(document.activeElement).toBe(model);
});

test('a failed test shows the reason and the fix of the server, not a format message', async () => {
  vi.spyOn(api, 'aiSettings').mockResolvedValue(
    aiSettings({
      model: 'm',
      test: {
        mode: 'not_available',
        tested_at: '2026-10-24T09:00:00Z',
        json_test: { passed: false, reason: 'The AI provider refused the API key.', fix: 'Add the API key of this AI provider.' },
        tool_test: { passed: false, reason: 'Not run, because the JSON test failed.' },
      },
    }),
  );
  const ai = await section();
  expect(ai.getByText('The AI provider refused the API key.')).toBeDefined();
  expect(ai.getByText('Add the API key of this AI provider.')).toBeDefined();
  expect(ai.queryByText(/required format/)).toBeNull();
  expect(ai.queryByText('Not run, because the JSON test failed.')).toBeNull();
});

test('the field rules match the server', () => {
  const draft = { endpoint: '', model: 'm', key: '', shareAccountIds: false, shareResourceIds: false, tagKeys: '', askBeforeNewProvider: true };
  expect(aiProblems(draft).endpoint).toBe('settings.ai.error.endpointEmpty');
  expect(aiProblems({ ...draft, endpoint: 'not a url' }).endpoint).toBe('settings.ai.error.endpoint');
  expect(aiProblems({ ...draft, endpoint: 'http://localhost:8080/v1' }).endpoint).toBeUndefined();
  expect(aiProblems({ ...draft, endpoint: 'http://[::1]:8080/v1' }).endpoint).toBeUndefined();
  expect(aiProblems({ ...draft, endpoint: 'http://127.0.0.2/v1' }).endpoint).toBeUndefined();
  expect(aiProblems({ ...draft, endpoint: 'http://192.168.1.4/v1' }).endpoint).toBe('settings.ai.error.https');
  expect(aiProblems({ ...draft, endpoint: 'https://api.example.com/v1', model: ' ' }).model).toBe('settings.ai.error.model');
  expect(isLocalEndpoint('https://localhost.example.com')).toBe(false);
  expect(sizeParts(0)).toEqual({ value: '0', unit: 'KB' });
  expect(sizeParts(3_250_000)).toEqual({ value: '3.1', unit: 'MB' });
});

test('a key for another address shows one message in the place of the key help, also while the user edits the address', async () => {
  vi.spyOn(api, 'aiSettings').mockResolvedValue(
    aiSettings({
      endpoint: 'https://api.example.com/v1',
      model: 'm',
      api_key_set: true,
      api_key_store: 'file',
      api_key_note: 'The key is too long for the keychain, so secrets.yaml holds it.',
    }),
  );
  const ai = await section();
  const key = ai.getByLabelText<HTMLInputElement>('API key');
  expect(key.getAttribute('aria-invalid')).toBe('false');
  expect(ai.getByText('The key is too long for the keychain, so secrets.yaml holds it.')).toBeDefined();
  const address = ai.getByLabelText('Address');
  await userEvent.clear(address);
  await userEvent.type(address, 'https://api.other.example/v1');
  const message = ai.getAllByText('The stored key is for another address. Type the key for this AI provider, or remove the stored key.');
  expect(message).toHaveLength(1);
  expect(key.getAttribute('aria-invalid')).toBe('true');
  expect(key.placeholder).toBe('Type the key for this AI provider');
  expect(key.getAttribute('aria-describedby')).toBe(message[0]?.id);
  // The help text keeps its place, hidden, so the form does not move.
  expect(ai.getByText('A file on this computer stores the key.').className).toMatch(/hidden/);
  await userEvent.type(key, 'sk-new');
  expect(message[0]?.getAttribute('aria-hidden')).toBe('true');
  expect(key.getAttribute('aria-invalid')).toBe('false');
});

test('the server flag shows the message for the saved address, and the test result does not repeat it', async () => {
  vi.spyOn(api, 'aiSettings').mockResolvedValue(
    aiSettings({
      endpoint: 'https://api.example.com/v1',
      model: 'm',
      api_key_set: true,
      api_key_store: 'keychain',
      api_key_other_host: true,
      test: {
        mode: 'not_available',
        tested_at: '2026-10-24T09:00:00Z',
        json_test: { passed: false, reason: 'The stored API key is for api.old.example.', fix: 'Type the API key for this AI provider.' },
        tool_test: { passed: false, reason: 'Not run, because the JSON test failed.' },
      },
    }),
  );
  const ai = await section();
  expect(ai.getAllByText(/another address/)).toHaveLength(1);
  expect(ai.queryByText('The stored API key is for api.old.example.')).toBeNull();
  expect(ai.getByText('Add the key for this address, then test again.')).toBeDefined();
});

test('a save whose test meets the key for another address shows the message once, not as an error above Save', async () => {
  vi.spyOn(api, 'aiSettings').mockResolvedValue(aiSettings({ endpoint: 'https://api.example.com/v1', model: 'm', api_key_set: true, api_key_store: 'file' }));
  vi.spyOn(api, 'updateAiSettings').mockImplementation((body: AiSettings) =>
    Promise.resolve(aiSettings({ ...body, api_key_set: true, api_key_store: 'file', api_key_other_host: true })),
  );
  vi.spyOn(api, 'testAiProvider').mockRejectedValue(
    new ApiError('problem', 409, {
      type: 'ai-not-ready',
      title: 'Conflict',
      status: 409,
      detail: 'The stored API key is for https://api.old.example/v1. Add the key for this AI provider.',
      fix: 'Type the API key for this AI provider.',
    }),
  );
  const ai = await section();
  await userEvent.click(ai.getByRole('button', { name: 'Save and test model' }));
  await waitFor(() => {
    expect(ai.getByText('Add the key for this address, then test again.')).toBeDefined();
  });
  expect(ai.getAllByText(/another address|stored API key/)).toHaveLength(1);
  expect(ai.queryByText('Not tested yet. Save and test the model to use it.')).toBeNull();
});

test('an address with a password shows the error at the field, and the server error goes there too', async () => {
  vi.spyOn(api, 'aiSettings').mockResolvedValue(aiSettings({ model: 'm' }));
  const ai = await section();
  const address = ai.getByLabelText<HTMLInputElement>('Address');
  const text = 'Remove the user name, password, and anything after ? or # from the address. Type the API key in its own field.';
  await userEvent.clear(address);
  await userEvent.type(address, 'http://user:pw@127.0.0.1:11434/v1');
  expect(ai.getByText(text).id).toBe(address.getAttribute('aria-describedby'));
  expect(address.getAttribute('aria-invalid')).toBe('true');
  // A check of the server that the page does not make. The field shows the words of the server.
  vi.spyOn(api, 'updateAiSettings').mockRejectedValue(
    new ApiError('problem', 422, {
      type: 'ai-endpoint-invalid',
      title: 'Unprocessable Entity',
      status: 422,
      detail: 'The address is not an http or https URL.',
      fix: 'Use a URL such as http://127.0.0.1:11434/v1.',
    }),
  );
  await userEvent.clear(address);
  await userEvent.type(address, 'http://127.0.0.1:11434/v1');
  await userEvent.click(ai.getByRole('button', { name: 'Save and test model' }));
  await waitFor(() => {
    expect(document.activeElement).toBe(address);
  });
  const server = ai.getByText('The address is not an http or https URL. Use a URL such as http://127.0.0.1:11434/v1.');
  expect(server.id).toBe(address.getAttribute('aria-describedby'));
  expect(address.getAttribute('aria-invalid')).toBe('true');
  expect(ai.queryByText(text)).toBeNull();
});

test('the hints of local and hosted keep their place, and the address help follows the choice', async () => {
  const ai = await section();
  const local = ai.getByText('All data stays on this computer.');
  const hosted = ai.getByText(/Questions and the data that they need go to the provider/);
  expect(hosted.className).toMatch(/hidden/);
  await userEvent.click(ai.getByRole('radio', { name: 'Hosted' }));
  expect(local.className).toMatch(/hidden/);
  expect(hosted.className).not.toMatch(/hidden/);
  const address = ai.getByLabelText('Address');
  expect(document.getElementById(address.getAttribute('aria-describedby') ?? '')?.textContent).toMatch(/starts with https/);
});

test('tag keys split on commas and semicolons, and a key with a space or more than 128 characters is an error', () => {
  const draft = { endpoint: 'http://127.0.0.1:11434/v1', model: 'm', key: '', shareAccountIds: false, shareResourceIds: false, askBeforeNewProvider: true };
  expect(aiProblems({ ...draft, tagKeys: 'env; team,app' }).tags).toBeUndefined();
  expect(aiProblems({ ...draft, tagKeys: 'env, cost center' }).tags).toBe('settings.ai.error.tagSpace');
  expect(aiProblems({ ...draft, tagKeys: 'k'.repeat(129) }).tags).toBe('settings.ai.error.tagLength');
  expect(aiProblems({ ...draft, tagKeys: 'k'.repeat(128) }).tags).toBeUndefined();
});
