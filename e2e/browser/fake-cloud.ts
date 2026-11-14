import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { COST_EXPLORER_TARGET, costExplorerHandler } from './fake-cost-explorer.ts';
import { s3Handler } from './fake-s3.ts';

export interface FakeCloud {
  // The address for CCD_FAKE_CLOUD_URL.
  address: string;
  close: () => Promise<void>;
}

// CCD_FAKE_CLOUD_URL is one address for all fakes. The header X-Amz-Target selects Cost Explorer, as in the AWS SDK.
// The months of the S3 export move by monthShift months. Cost Explorer has totals for each day of each period.
export async function startFakeCloud(monthShift: number): Promise<FakeCloud> {
  const s3 = s3Handler(monthShift);
  const costExplorer = costExplorerHandler();
  const server = createServer((request, response) => {
    if (request.headers['x-amz-target'] === COST_EXPLORER_TARGET) costExplorer(request, response);
    else s3(request, response);
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const { port } = server.address() as AddressInfo;
  return {
    address: `http://127.0.0.1:${String(port)}`,
    close: () =>
      new Promise((done) => {
        server.close(() => {
          done();
        });
      }),
  };
}
