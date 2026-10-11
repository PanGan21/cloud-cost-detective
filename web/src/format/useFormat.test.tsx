import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { useFormat } from './useFormat.ts';

afterEach(cleanup);

function Sample() {
  const format = useFormat();
  return (
    <p data-testid="sample">
      {format.period({ from: '2026-06-13', to: '2026-10-10' })} | {format.money({ amount: '1234.5', currency: 'USD' })} |{' '}
      {format.list(['USD', 'EUR'])}
    </p>
  );
}

test('the number format changes numbers but not the language of dates and lists', async () => {
  renderWithApp(<Sample />, { locale: 'de-DE' });
  expect((await screen.findByTestId('sample')).textContent).toBe('Jun 13 to Oct 10, 2026 | 1.234,50 USD | USD and EUR');
});

function Percents() {
  const format = useFormat();
  return <p data-testid="percents">{[format.percent('0.24'), format.percent('0.37349'), format.percent('-0.674', true)].join('|')}</p>;
}

test('a percent has one decimal and never breaks before the percent sign', async () => {
  renderWithApp(<Percents />);
  expect((await screen.findByTestId('percents')).textContent).toBe('24.0\u00a0%|37.3\u00a0%|−67.4\u00a0%');
});

function Nodes() {
  const format = useFormat();
  return <p data-testid="nodes">{format.listNodes([<b key="a">USD</b>, <b key="b">EUR</b>, <b key="c">GBP</b>])}</p>;
}

test('a list of elements uses the UI language too', async () => {
  renderWithApp(<Nodes />, { locale: 'de-DE' });
  expect((await screen.findByTestId('nodes')).textContent).toBe('USD, EUR, and GBP');
});
