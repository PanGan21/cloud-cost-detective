import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { MonthSelect } from './MonthSelect.tsx';

afterEach(cleanup);

// The select has the width of the longest month name, so a shorter list of months never changes its width.
test('holds every month name of the year in a hidden sizer next to the select', async () => {
  const may = { from: '2026-05-01', to: '2026-05-31' };
  const { container } = renderWithApp(<MonthSelect id="m" months={[may]} value={may} onChange={() => undefined} />);
  await screen.findByRole('combobox');
  const sizer = container.querySelector('[aria-hidden="true"]');
  expect(sizer?.children).toHaveLength(12);
  expect(sizer?.textContent).toContain('September 2026');
  expect(screen.getAllByRole('option')).toHaveLength(1);
});
