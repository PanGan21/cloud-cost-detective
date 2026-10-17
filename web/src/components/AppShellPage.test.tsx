import { act, cleanup, render } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import { usePageChange } from './AppShellPage.ts';

afterEach(cleanup);

function Page({ pathname, focusOwnField }: { pathname: string; focusOwnField: boolean }) {
  usePageChange('Title', pathname);
  return (
    <main id="main" tabIndex={-1}>
      {/* A screen that puts focus in its own field when it opens, as Explore does after "/". */}
      <input aria-label="Field" ref={(input) => (focusOwnField ? input?.focus() : undefined)} />
    </main>
  );
}

test('does not move focus on the first load', () => {
  render(<Page pathname="/" focusOwnField={false} />);
  expect(document.activeElement).toBe(document.body);
});

test('moves focus to the content after a change of screen', () => {
  const view = render(<Page pathname="/" focusOwnField={false} />);
  act(() => {
    view.rerender(<Page pathname="/data" focusOwnField={false} />);
  });
  expect(document.activeElement?.id).toBe('main');
});

test('does not take focus from a screen that set its own focus', () => {
  const view = render(<Page pathname="/" focusOwnField={false} />);
  act(() => {
    view.rerender(<Page key="explore" pathname="/explore" focusOwnField />);
  });
  expect(document.activeElement?.getAttribute('aria-label')).toBe('Field');
});
