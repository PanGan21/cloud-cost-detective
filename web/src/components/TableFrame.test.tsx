import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { TableFrame } from './TableFrame.tsx';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// jsdom has no layout, so the test gives the frame its sizes and an observer that reports at once.
function stubSizes(scrollWidth: number, clientWidth: number) {
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(scrollWidth);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(clientWidth);
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(private readonly callback: () => void) {}
      observe() {
        this.callback();
      }
      disconnect() {}
    },
  );
}

test('a frame that scrolls takes focus and has a name', () => {
  stubSizes(900, 400);
  render(
    <TableFrame label="Records table">
      <table />
    </TableFrame>,
  );
  const frame = screen.getByRole('region', { name: 'Records table' });
  expect(frame.tabIndex).toBe(0);
});

test('a frame that does not scroll adds no tab stop', () => {
  stubSizes(400, 400);
  const { container } = render(
    <TableFrame label="Records table">
      <table />
    </TableFrame>,
  );
  expect(screen.queryByRole('region')).toBeNull();
  expect(container.firstElementChild?.hasAttribute('tabindex')).toBe(false);
});
