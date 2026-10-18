import type { Theme } from '../api/types.ts';

// The system theme follows the color scheme of the system, so it needs no attribute.
export function applyTheme(theme: Theme): void {
  if (theme === 'system') {
    delete document.documentElement.dataset.theme;
  } else {
    document.documentElement.dataset.theme = theme;
  }
}
