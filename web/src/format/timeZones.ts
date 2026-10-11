// An IANA time zone name that Intl knows. "Local" is not a name that the server accepts.
export function isTimeZone(name: string): boolean {
  if (name === '' || name === 'Local') return false;
  try {
    new Intl.DateTimeFormat('en', { timeZone: name });
    return true;
  } catch {
    return false;
  }
}

export function timeZoneNames(current: string): string[] {
  const names = ['UTC', ...Intl.supportedValuesOf('timeZone').filter((name) => name !== 'UTC')];
  return current === '' || names.includes(current) ? names : [current, ...names];
}
