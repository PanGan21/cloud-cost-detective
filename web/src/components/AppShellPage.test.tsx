import { act, cleanup, render } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import { useState } from 'react';
import { ScreenTitleContext, usePageChange, useScreenTitle } from './AppShellPage.ts';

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

function Screen({ title }: { title: string }) {
  useScreenTitle(title);
  return null;
}

// Like the shell: the route names the page, unless the screen names it.
function Shell({ showScreen }: { showScreen: boolean }) {
  const [page, setPage] = useState<string | undefined>(undefined);
  usePageChange(page ?? 'Findings', '/findings');
  return <ScreenTitleContext value={setPage}>{showScreen ? <Screen title='Spike in Data Transfer' /> : null}</ScreenTitleContext>;
}

test('a screen names its page in the tab until it closes', () => {
  const view = render(<Shell showScreen />);
  expect(document.title).toBe('Spike in Data Transfer');
  view.rerender(<Shell showScreen={false} />);
  expect(document.title).toBe('Findings');
});
