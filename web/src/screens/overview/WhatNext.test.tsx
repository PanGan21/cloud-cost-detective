import type { UseQueryResult } from '@tanstack/react-query';
import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import type { FindingList } from '../../api/types.ts';
import { spikeSummary } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { WhatNext } from './WhatNext.tsx';

afterEach(cleanup);

const TITLE = 'Price for each unit of vm-standard-4 in prod-main rose 15.0 % from Sep 6';

function query(): UseQueryResult<FindingList> {
  const list = { findings: [{ ...spikeSummary, title: TITLE }], total: 1 } as FindingList;
  return { data: list, isPending: false, isError: false, error: null } as UseQueryResult<FindingList>;
}

test('a finding title from the server takes the number format of the user', async () => {
  renderWithApp(<WhatNext currency="USD" query={query()} />, { locale: 'de-DE' });
  expect(await screen.findByRole('link', { name: 'Price for each unit of vm-standard-4 in prod-main rose 15,0 % from Sep 6' })).toBeTruthy();
});

test('with en-US the title stays as the server wrote it', async () => {
  renderWithApp(<WhatNext currency="USD" query={query()} />);
  expect(await screen.findByRole('link', { name: TITLE })).toBeTruthy();
});
