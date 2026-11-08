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

function Periods() {
  const format = useFormat();
  return <p data-testid="periods">{[format.period({ from: '2026-08-26', to: '2026-08-26' }), format.period({ from: '2026-08-26', to: '2026-08-28' })].join('|')}</p>;
}

test('a period of one day shows one date', async () => {
  renderWithApp(<Periods />);
  expect((await screen.findByTestId('periods')).textContent).toBe('Aug 26, 2026|Aug 26 to Aug 28, 2026');
});

function YearRanges() {
  const format = useFormat();
  return <p data-testid="year-ranges">{format.period({ from: '2026-09-01', to: '2027-01-05' })}</p>;
}

test('a period over two years shows the year on both ends', async () => {
  renderWithApp(<YearRanges />);
  expect((await screen.findByTestId('year-ranges')).textContent).toBe('Sep 1, 2026 to Jan 5, 2027');
});

function Rates() {
  const format = useFormat();
  return <p data-testid="rates">{[format.rate('0.2', 'USD'), format.rate('0.23', 'USD'), format.rate('0.03', 'USD'), format.rate('1.23456', 'CLF')].join('|')}</p>;
}

test('unit rates have the same decimals, and at least the decimals of the currency', async () => {
  renderWithApp(<Rates />);
  expect((await screen.findByTestId('rates')).textContent).toBe('0.2000|0.2300|0.0300|1.2346');
});

function Metrics() {
  const format = useFormat();
  const values = [
    format.metricValue('10737418240', 'bytes', false, 'k8s_memory_request_bytes'),
    format.metricValue('3758096384', 'bytes', false, 'k8s_memory_usage_bytes'),
    format.metricValue('10737418240', 'bytes'),
    format.metricValue('1', 'cores'),
    format.metricValue('1.5', 'cores'),
  ];
  return <p data-testid="metrics">{values.join('|')}</p>;
}

test('the memory of Kubernetes shows in GiB, other sizes in GB, and one core is singular', async () => {
  renderWithApp(<Metrics />, { locale: 'de-DE' });
  expect((await screen.findByTestId('metrics')).textContent).toBe('10\u00a0GiB|3,5\u00a0GiB|10,7\u00a0GB|1\u00a0core|1,5\u00a0cores');
});
