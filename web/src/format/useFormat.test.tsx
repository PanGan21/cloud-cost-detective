import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { useFormat } from './useFormat.ts';

afterEach(cleanup);

function Sample() {
  const format = useFormat();
  return (
    <p data-testid="sample">
      {format.period({ from: '2026-06-13', to: '2026-10-10' })} | {format.money({ amount: '1234.5', currency: 'USD' })}
    </p>
  );
}

test('the number format changes numbers but not the language of dates', async () => {
  renderWithApp(<Sample />, { locale: 'de-DE' });
  expect((await screen.findByTestId('sample')).textContent).toBe('Jun 13 to Oct 10, 2026 | 1.234,50 USD');
});
