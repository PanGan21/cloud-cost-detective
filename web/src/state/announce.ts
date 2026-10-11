import { createContext, useContext } from 'react';

export const AnnounceContext = createContext<(message: string) => void>(() => undefined);

// Shows a status message, such as "Imported 12,402 rows.", and reads it to screen readers.
export function useAnnounce(): (message: string) => void {
  return useContext(AnnounceContext);
}
