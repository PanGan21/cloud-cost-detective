import { describe, expect, test } from 'vitest';
import { absDecimal, addRatios, compareDecimals, decimalLiteral, decimalSign, plainDecimal, ratioToPercent } from './decimal.ts';

describe('decimal strings', () => {
  test('accepts only the plain form that the API sends', () => {
    expect(decimalLiteral('-12.5000000000')).toBe('-12.5000000000');
    for (const bad of ['1e3', 'NaN', 'Infinity', '', '.5', '1.', '+1', '1,5']) {
      expect(() => decimalLiteral(bad)).toThrow(/is not a decimal/);
    }
  });

  test('drops the trailing zeros for an input field', () => {
    expect(plainDecimal('20.0000000000')).toBe('20');
    expect(plainDecimal('3.5000')).toBe('3.5');
    expect(plainDecimal('100')).toBe('100');
    expect(plainDecimal('-0.000')).toBe('0');
  });

  test('reads the sign without arithmetic', () => {
    expect(decimalSign('12.3')).toBe(1);
    expect(decimalSign('-0.0001')).toBe(-1);
    expect(decimalSign('-0.0000000000')).toBe(0);
    expect(decimalSign('0')).toBe(0);
    expect(absDecimal('-4.20')).toBe('4.20');
  });

  test('moves the decimal point for percentages', () => {
    expect(ratioToPercent('0.2734')).toBe('27.34');
    expect(ratioToPercent('-0.05')).toBe('-5');
    expect(ratioToPercent('1.5')).toBe('150');
    expect(ratioToPercent('0.001')).toBe('0.1');
    expect(ratioToPercent('12')).toBe('1200');
  });

  test('compares and adds ratios exactly', () => {
    expect(compareDecimals('0.0199999999', '0.02')).toBe(-1);
    expect(compareDecimals('0.02', '0.0200')).toBe(0);
    expect(compareDecimals('-1', '-2')).toBe(1);
    expect(addRatios(['0.1', '0.2'])).toBe('0.3');
    expect(addRatios(['0.591', '0.29', '-0.0005'])).toBe('0.8805');
    expect(addRatios(['-0.25', '-0.5'])).toBe('-0.75');
  });
});
