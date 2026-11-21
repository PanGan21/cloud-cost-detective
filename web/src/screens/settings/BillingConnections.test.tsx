import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { aBillingConnection, aConnection, billingConnectors, programConnector } from '../../test/connections.ts';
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
  // A change of the value removes its old error, and the help shows again.
  await userEvent.type(field, 'x');
  expect(within(dialog).queryByText("The export name can have only letters, digits, and the characters ! - _ . * ' ( ).")).toBeNull();
  expect(field.getAttribute('aria-invalid')).toBe('false');
  expect(within(dialog).getByText('The name of the data export or of the Cost and Usage Report.')).toBeDefined();
});

test('a save after a field error clears the "Not saved." message', async () => {
  vi.spyOn(api, 'createConnection').mockResolvedValue(aBillingConnection());
  vi.spyOn(api, 'setConnectionSecret').mockResolvedValue(aBillingConnection());
  vi.spyOn(api, 'testConnection').mockResolvedValue({ ready: false, checks: [] });
  const dialog = await openPanel();
  const history = within(dialog).getByLabelText('History');
  await userEvent.clear(history);
  await userEvent.type(history, '99');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await screen.findByText(/^Not saved\./)).toBeDefined();
  await userEvent.clear(history);
  await userEvent.type(history, '3');
  await userEvent.type(within(dialog).getByLabelText('Bucket'), 'my-billing');
  await userEvent.type(within(dialog).getByLabelText('Export name'), 'ccd-focus');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('Saved. Fix the failed checks, then test again.')).toBeDefined();
  expect(screen.queryByText(/^Not saved\./)).toBeNull();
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
  const command = within(dialog).getByText((_, element) => element?.tagName === 'PRE' && element.textContent.startsWith('aws iam put-user-policy --user-name USER'));
  // Each word of a command stays on one line where it fits, so a flag does not break at its hyphens.
  expect(within(command).getByText('--policy-name').tagName).toBe('SPAN');
  await userEvent.type(within(dialog).getByLabelText('Bucket'), 'my-billing');
  expect(await within(dialog).findByText('Select the S3 bucket my-billing.')).toBeDefined();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy aws-read-policy.json' }));
  expect(writeText).toHaveBeenCalledWith('{"Version": "2012-10-17"}');
  expect(await within(dialog).findByRole('button', { name: 'Copied' })).toBeDefined();
});

test('a value that is not valid gets a placeholder in the steps, and each field says what is wrong', async () => {
  const invalid = [
    { field: 'bucket', message: 'The bucket must have 3 to 63 lowercase letters, digits, dots, and hyphens.' },
    { field: 'export', message: "The export name can have only letters, digits, and the characters ! - _ . * ' ( )." },
  ];
  const setup = vi.spyOn(api, 'connectorSetup').mockImplementation((_, config) =>
    Promise.resolve(
      config.bucket === 'My_Bucket'
        ? { steps: [{ text: 'Select the S3 bucket BUCKET.' }], files: [], invalid }
        : { steps: [{ text: `Select the S3 bucket ${typeof config.bucket === 'string' && config.bucket !== '' ? config.bucket : 'BUCKET'}.` }], files: [], invalid: [] },
    ),
  );
  const dialog = await openPanel();
  await userEvent.click(within(dialog).getByText('How to create the export'));
  expect(await within(dialog).findByText('Select the S3 bucket BUCKET.')).toBeDefined();
  await userEvent.type(within(dialog).getByLabelText('Bucket'), 'My_Bucket');
  expect(await within(dialog).findByText('The steps show a placeholder for each value that is not valid:')).toBeDefined();
  expect(within(dialog).getByText('The bucket must have 3 to 63 lowercase letters, digits, dots, and hyphens.', { selector: 'li' })).toBeDefined();
  expect(within(dialog).getByText("The export name can have only letters, digits, and the characters ! - _ . * ' ( ).", { selector: 'li' })).toBeDefined();
  expect(within(dialog).getByText('Select the S3 bucket BUCKET.')).toBeDefined();
  // One request for each pause in the typing, not one for each key.
  expect(setup.mock.calls.length).toBeLessThanOrEqual(3);
  expect(within(dialog).queryByRole('alert')).toBeNull();
});

test('a new secret access key says where the secret goes', async () => {
  const dialog = await openPanel();
  await userEvent.selectOptions(within(dialog).getByLabelText('Sign-in'), 'Access key');
  expect(within(dialog).getByText('The secret store of this computer keeps the secret access key.')).toBeDefined();
  await userEvent.type(within(dialog).getByLabelText('Secret access key'), 'abc');
  expect(within(dialog).getByText('The secret store of this computer keeps the secret access key.')).toBeDefined();
});

test('a sign-in with one choice shows as text', async () => {
  const oneSignIn = billingConnectors.map((connector) =>
    connector.id === 'aws_cost_api'
      ? { ...connector, fields: connector.fields.map((field) => (field.name === 'auth' ? { ...field, options: ['profile'] } : field)) }
      : connector,
  );
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: oneSignIn });
  const dialog = await openPanel();
  await userEvent.click(within(dialog).getByRole('radio', { name: /^AWS cost totals/ }));
  expect(within(dialog).queryByRole('combobox', { name: 'Sign-in' })).toBeNull();
  expect(within(dialog).getByText('AWS profile on this computer')).toBeDefined();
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

test('an enabled program shows in the group Programs, with the trust note and what the program says it reads', async () => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: [...billingConnectors, programConnector] });
  const dialog = await openPanel();
  const programs = within(dialog).getByRole('group', { name: 'Programs' });
  const choice = within(programs).getByRole('radio', { name: /^CMDB/ });
  expect(within(within(dialog).getByRole('group', { name: 'Usage data' })).getAllByRole('radio')).toHaveLength(4);
  expect(within(dialog).queryByText('Third-party program. The tool cannot limit its requests.')).toBeNull();
  await userEvent.click(choice);
  expect(within(dialog).getByText('Servers and volumes from the CMDB')).toBeDefined();
  expect(within(dialog).getByText('Third-party program. The tool cannot limit its requests.')).toBeDefined();
  expect(within(dialog).getByRole('heading', { name: 'The program says it reads:' })).toBeDefined();
  expect(within(dialog).getByText('The server list of the CMDB API')).toBeDefined();
  expect(within(dialog).queryByRole('button', { name: 'Show the policy' })).toBeNull();
  expect(within(dialog).queryByText('The tool blocks every other request.')).toBeNull();
  expect(within(dialog).getByLabelText('API address')).toBeDefined();
});

test('the table shows the name of the program as the type of its connection', async () => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: [...billingConnectors, programConnector] });
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection({ connector: 'custom.cmdb', name: 'CMDB prod', target: 'https://cmdb.example.com' })] });
  renderWithApp(<ConnectionsSection />);
  const row = (await screen.findByRole('rowheader', { name: 'CMDB prod' })).closest('tr') as HTMLElement;
  expect(within(row).getByText('CMDB')).toBeDefined();
});
