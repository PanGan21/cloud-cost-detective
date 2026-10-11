// Joins class names and drops the empty ones, for example a CSS module class that does not exist.
export function cx(...names: (string | false | null | undefined)[]): string {
  return names.filter((name) => typeof name === 'string' && name !== '').join(' ');
}
