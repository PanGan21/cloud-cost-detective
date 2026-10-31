// For aria-describedby: the help text of a field, or its error in the same place (FieldNotes).
export function describedBy(id: string, problem: string | undefined): string {
  return problem === undefined ? `${id}-help` : `${id}-error`;
}
