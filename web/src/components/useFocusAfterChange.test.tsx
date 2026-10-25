import { cleanup, renderHook } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { useFocusAfterChange } from './useFocusAfterChange.ts';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  document.body.replaceChildren();
});

function focusTargetAt(top: number): { target: HTMLButtonElement; scroll: ReturnType<typeof vi.fn> } {
  const target = document.createElement('button');
  document.body.append(target);
  vi.spyOn(target, 'getBoundingClientRect').mockReturnValue({ top, bottom: top + 20 } as DOMRect);
  const scroll = vi.fn();
  target.scrollIntoView = scroll;
  vi.spyOn(window, 'getComputedStyle').mockReturnValue({ scrollPaddingTop: '72px' } as CSSStyleDeclaration);
  const { result, rerender } = renderHook(({ change }) => useFocusAfterChange(change), { initialProps: { change: 0 } });
  result.current(() => target);
  rerender({ change: 1 });
  return { target, scroll };
}

test('a target under the sticky top bar scrolls into view', () => {
  const { target, scroll } = focusTargetAt(40);
  expect(document.activeElement).toBe(target);
  expect(scroll).toHaveBeenCalledWith({ block: 'nearest' });
});

test('a target below the sticky top bar gets focus with no scroll', () => {
  const { target, scroll } = focusTargetAt(100);
  expect(document.activeElement).toBe(target);
  expect(scroll).not.toHaveBeenCalled();
});
