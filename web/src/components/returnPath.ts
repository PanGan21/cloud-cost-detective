// A link opened with no valid token shows "This link has expired". After the user opens the address
// that ccd start printed, the app opens the first link again. The tab keeps it in sessionStorage.
const KEY = 'ccd.returnPath';

// Only a path of this app: one "/" at the start, so that the value can never lead to another site.
function isAppPath(path: string): boolean {
  return path.startsWith('/') && !path.startsWith('//') && !path.includes('\\');
}

export function rememberReturnPath(path: string): void {
  if (path === '/' || !isAppPath(path)) return;
  try {
    sessionStorage.setItem(KEY, path);
  } catch {
    // Storage can be off, for example in a private window. The user then starts on the Overview.
  }
}

// Runs before the router starts. The start address of ccd opens "/", so only that address returns to the first link.
export function restoreReturnPath(): void {
  let path: string | null;
  try {
    path = sessionStorage.getItem(KEY);
    sessionStorage.removeItem(KEY);
  } catch {
    return;
  }
  if (path === null || !isAppPath(path) || window.location.pathname !== '/' || window.location.search !== '') return;
  window.history.replaceState(window.history.state, '', path);
}
