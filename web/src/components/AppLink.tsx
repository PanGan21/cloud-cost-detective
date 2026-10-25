import type { AnchorHTMLAttributes, MouseEvent } from 'react';
import { useGo } from '../state/url.ts';

type AppLinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href' | 'onClick'> & { href: string };

// A link inside the app. A plain click changes the route without a page load. Other clicks keep browser behavior.
export function AppLink({ href, children, ...rest }: AppLinkProps) {
  const go = useGo();
  const navigate = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    go(href);
  };
  return (
    <a href={href} onClick={navigate} {...rest}>
      {children}
    </a>
  );
}
