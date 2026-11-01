import { fireEvent, render, screen } from '@testing-library/react';
import { expect, test } from 'vitest';
import { useAnnounce } from '../state/announce.ts';
import { Announcer } from './Announcer.tsx';

const MESSAGE = 'Changed “Keep logs for”. The estimate is new.';

function SaveButton() {
  const announce = useAnnounce();
  return (
    <button
      type="button"
      onClick={() => {
        announce(MESSAGE);
      }}
    >
      Save
    </button>
  );
}

test('a second message with the same text is a new node, so a screen reader reads it again', () => {
  render(
    <Announcer>
      <SaveButton />
    </Announcer>,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  const first = screen.getByRole('status').firstElementChild;
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  const second = screen.getByRole('status').firstElementChild;
  expect(second?.textContent).toBe(MESSAGE);
  expect(second).not.toBe(first);
});
