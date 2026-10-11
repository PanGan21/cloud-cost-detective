import { createContext, useContext } from 'react';

export interface MenuControls {
  // Closes the menu and gives focus back to its link.
  close: () => void;
  // Gives focus to the link of the menu, for example when the focused item goes away.
  focusLabel: () => void;
}

export const MenuContext = createContext<MenuControls | null>(null);

export function useMenu(): MenuControls {
  const controls = useContext(MenuContext);
  if (controls === null) throw new Error('useMenu works only inside a Menu. Render the component as a child of Menu.');
  return controls;
}
