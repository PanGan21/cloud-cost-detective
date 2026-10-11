let revealPending = false;

// The bridge chart plays its one orchestrated reveal after an import, not on every visit.
export function requestReveal(): void {
  revealPending = true;
}

export function isRevealPending(): boolean {
  return revealPending;
}

export function clearReveal(): void {
  revealPending = false;
}
