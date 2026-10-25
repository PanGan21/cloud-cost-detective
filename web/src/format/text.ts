// A text such as "Jul 1 to Sep 29" stays on one line, so that a line break never splits a date.
export function keepTogether(text: string): string {
  return text.replaceAll(' ', ' ');
}
