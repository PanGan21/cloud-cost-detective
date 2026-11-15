import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { aBillingConnection, billingConnectors } from '../../test/connections.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ConnectionsSection } from './ConnectionsSection.tsx';

const WORKSPACE = { name: 'demo', path: '/tmp/demo', version: '0.8.0', empty: false, local_path_imports: true };

beforeEach(() => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
  vi.spyOn(api, 'workspace').mockResolvedValue(WORKSPACE);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

async function openPanel(): Promise<HTMLElement> {
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  return screen.findByRole('dialog', { name: 'Add connection' });
}

test('the panel groups the choices, and the first billing choice has the focus', async () => {
  const dialog = await openPanel();
  const billing = within(dialog).getByRole('group', { name: 'Billing data' });
  expect(within(billing).getAllByRole('radio').map((radio) => radio.closest('label')?.querySelector('span')?.textContent)).toEqual([
    'AWS billing export',
    'Google Cloud billing export',
    'AWS cost totalsQuick start',
  ]);
  expect(within(within(dialog).getByRole('group', { name: 'Usage data' })).getAllByRole('radio')).toHaveLength(4);
  const aws = within(dialog).getByRole<HTMLInputElement>('radio', { name: /^AWS billing export/ });
  expect(aws.checked).toBe(true);
  await waitFor(() => {
    expect(document.activeElement).toBe(aws);
  });
  expect(within(dialog).getByLabelText('History')).toHaveProperty('value', '3');
  expect(within(dialog).getByText('months before this month')).toBeDefined();
  // The test names a billing field that is empty, so the panel does not call such a field optional.
  expect(within(dialog).queryByText(/optional/i)).toBeNull();
});

test('an export name with other characters shows the error of the server at its field', async () => {
  vi.spyOn(api, 'createConnection').mockRejectedValue(
    new ApiError('problem', 422, {
      type: 'connection-invalid',
      title: 'Unprocessable Entity',
      status: 422,
      detail: "The export name can have only letters, digits, and the characters ! - _ . * ' ( ).",
      fix: 'Type only the name of the export, for example ccd-focus.',
      errors: [{ location: 'body.config.export', message: "The export name can have only letters, digits, and the characters ! - _ . * ' ( )." }],
    }),
  );
  const dialog = await openPanel();
  const field = within(dialog).getByLabelText('Export name');
  await userEvent.type(field, 'billing/ccd-focus');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  await waitFor(() => {
    expect(document.activeElement).toBe(field);
  });
  expect(within(dialog).getByText("The export name can have only letters, digits, and the characters ! - _ . * ' ( ).")).toBeDefined();
});

test('a profile that the tool cannot use fails the test with its fix', async () => {
  const stored = aBillingConnection({ ready: false, config: { ...aBillingConnection().config, auth: 'profile', profile: 'sso' } });
  vi.spyOn(api, 'createConnection').mockResolvedValue(stored);
  vi.spyOn(api, 'testConnection').mockResolvedValue({
    ready: false,
    checks: [
      {
        state: 'failed',
        text: 'The tool cannot use the credential source of the profile sso.',
        fix: 'Use a profile with access keys, AWS IAM Identity Center, or credential_process. Or use an access key.',
        field: 'profile',
      },
    ],
  });
  const dialog = await openPanel();
  await userEvent.type(within(dialog).getByLabelText('Bucket'), 'my-billing');
  await userEvent.clear(within(dialog).getByLabelText('Profile'));
  await userEvent.type(within(dialog).getByLabelText('Profile'), 'sso');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('The tool cannot use the credential source of the profile sso.')).toBeDefined();
  expect(within(dialog).getByText('Use a profile with access keys, AWS IAM Identity Center, or credential_process. Or use an access key.')).toBeDefined();
});

test('a field with "when" shows only for its sign-in', async () => {
  const dialog = await openPanel();
  expect(within(dialog).getByLabelText('Profile')).toHaveProperty('value', 'default');
  expect(within(dialog).queryByLabelText('Access key ID')).toBeNull();
  await userEvent.selectOptions(within(dialog).getByLabelText('Sign-in'), 'Access key');
  expect(within(dialog).queryByLabelText('Profile')).toBeNull();
  expect(within(dialog).getByLabelText('Access key ID')).toBeDefined();
  expect(within(dialog).getByLabelText('Secret access key')).toHaveProperty('type', 'password');
});

test('a server that does not bind to 127.0.0.1 selects the access key', async () => {
  vi.spyOn(api, 'workspace').mockResolvedValue({ ...WORKSPACE, local_path_imports: false });
  const dialog = await openPanel();
  const signIn = within(dialog).getByLabelText<HTMLSelectElement>('Sign-in');
  expect(signIn.value).toBe('access_key');
  expect(within(signIn).getByRole<HTMLOptionElement>('option', { name: 'AWS profile on this computer' }).disabled).toBe(true);
  expect(within(dialog).getByText(/The sign-in on this computer needs a server on 127\.0\.0\.1\./)).toBeDefined();
});

test('a quick start explains what it gives and what Cost Explorer bills', async () => {
  const dialog = await openPanel();
  await userEvent.click(within(dialog).getByRole('radio', { name: /^AWS cost totals/ }));
  expect(within(dialog).getByText(/^A quick start gives daily totals by service and account, with no export\./)).toBeDefined();
  expect(within(dialog).getByText(/Cost Explorer bills about 0\.01 USD for each request\. A daily fetch sends about 2 to 4 requests\./)).toBeDefined();
  expect(within(dialog).getByText('How to give access')).toBeDefined();
  expect(within(dialog).getByText('Daily totals by service and account, through one POST request type')).toBeDefined();
});

test('a history outside its range is not saved, and the error names the range', async () => {
  const create = vi.spyOn(api, 'createConnection');
  const dialog = await openPanel();
  const field = within(dialog).getByLabelText('History');
  await userEvent.clear(field);
  await userEvent.type(field, '40');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('Enter a whole number from 0 to 36.')).toBeDefined();
  expect(document.activeElement).toBe(field);
  expect(create).not.toHaveBeenCalled();
});

test('Save and test sends the history as a number and stores the secret access key', async () => {
  const stored = aBillingConnection({ ready: false });
  const create = vi.spyOn(api, 'createConnection').mockResolvedValue(stored);
  const secret = vi.spyOn(api, 'setConnectionSecret').mockResolvedValue(stored);
  vi.spyOn(api, 'testConnection').mockResolvedValue({ ready: true, checks: [{ state: 'warning', text: 'No export files yet.' }] });
  const dialog = await openPanel();
  await userEvent.type(within(dialog).getByLabelText('Bucket'), 'my-billing');
  await userEvent.selectOptions(within(dialog).getByLabelText('Sign-in'), 'Access key');
  await userEvent.type(within(dialog).getByLabelText('Access key ID'), 'AKIAEXAMPLE');
  await userEvent.type(within(dialog).getByLabelText('Secret access key'), 'not-a-real-key');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('Saved and tested. The first fetch starts now.')).toBeDefined();
  expect(create).toHaveBeenCalledWith(
    expect.objectContaining({
      connector: 'aws_export',
      config: expect.objectContaining({ bucket: 'my-billing', auth: 'access_key', access_key_id: 'AKIAEXAMPLE', history_months: 3 }) as unknown,
    }),
  );
  expect(secret).toHaveBeenCalledWith('b1', 'not-a-real-key');
  expect(within(dialog).getByText('No export files yet.')).toBeDefined();
});

test('the steps of the setup helper follow the fields, and Copy says Copied', async () => {
  const setup = vi.spyOn(api, 'connectorSetup').mockImplementation((_, config) =>
    Promise.resolve({
      steps: [
        { text: `Select the S3 bucket ${config.bucket === '' ? 'BUCKET' : JSON.stringify(config.bucket).slice(1, -1)}.` },
        {
          text: 'Give the identity of the tool the read policy in aws-read-policy.json. For an IAM user, use this command:',
          copy: 'aws iam put-user-policy --user-name USER --policy-name ccd-billing-read --policy-document file://aws-read-policy.json',
        },
      ],
      files: [{ name: 'aws-read-policy.json', text: '{"Version": "2012-10-17"}' }],
      invalid: [],
    }),
  );
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
  const dialog = await openPanel();
  expect(setup).not.toHaveBeenCalled();
  await userEvent.click(within(dialog).getByText('How to create the export'));
  expect(await within(dialog).findByText('Select the S3 bucket BUCKET.')).toBeDefined();
  expect(within(dialog).getByText('The tool never changes your cloud account. You do these steps with your own permissions.')).toBeDefined();
  expect(within(dialog).getByText('Give the identity of the tool the read policy in aws-read-policy.json. For an IAM user, use this command:')).toBeDefined();
  expect(within(dialog).getByText(/^aws iam put-user-policy --user-name USER/)).toBeDefined();
  await userEvent.type(within(dialog).getByLabelText('Bucket'), 'my-billing');
  expect(await within(dialog).findByText('Select the S3 bucket my-billing.')).toBeDefined();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy aws-read-policy.json' }));
  expect(writeText).toHaveBeenCalledWith('{"Version": "2012-10-17"}');
  expect(await within(dialog).findByRole('button', { name: 'Copied' })).toBeDefined();
});

test('the setup helper of another choice asks with the fields of that choice', async () => {
  const setup = vi.spyOn(api, 'connectorSetup').mockResolvedValue({ steps: [{ text: 'Open Cost Explorer.' }], files: [], invalid: [] });
  const dialog = await openPanel();
  await userEvent.click(within(dialog).getByText('How to create the export'));
  await waitFor(() => {
    expect(setup).toHaveBeenCalledWith('aws_export', expect.objectContaining({ bucket: '' }));
  });
  await userEvent.click(within(dialog).getByRole('radio', { name: /^AWS cost totals/ }));
  await userEvent.click(within(dialog).getByText('How to give access'));
  expect(await within(dialog).findByText('Open Cost Explorer.')).toBeDefined();
  expect(setup).not.toHaveBeenCalledWith('aws_cost_api', expect.objectContaining({ bucket: '' }));
});

test('the service account key accepts a dropped JSON file', async () => {
  const dialog = await openPanel();
  await userEvent.click(within(dialog).getByRole('radio', { name: /^Google Cloud billing export/ }));
  await userEvent.selectOptions(within(dialog).getByLabelText('Sign-in'), 'Service account key');
  const field = within(dialog).getByLabelText<HTMLInputElement>('Service account key');
  const file = new File(['{"type": "service_account"}\n'], 'key.json', { type: 'application/json' });
  const drop = new Event('drop', { bubbles: true, cancelable: true });
  Object.defineProperty(drop, 'dataTransfer', { value: { files: [file] } });
  field.dispatchEvent(drop);
  await waitFor(() => {
    expect(field.value).toBe('{"type": "service_account"}');
  });
  expect(within(dialog).getByText('Read the key from key.json. Only its text goes to the secret store.')).toBeDefined();
});
