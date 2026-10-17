import type { MouseEvent } from 'react';
import { AppLink } from './AppLink.tsx';
import { isPlainClick } from './plainClick.ts';
import styles from './EvidenceMark.module.css';

interface EvidenceMarkProps {
  label: string;
  href?: string | undefined;
  title?: string | undefined;
  // Opens an overlay, such as the records drawer, instead of a route.
  onOpen?: (() => void) | undefined;
}

// The highlighter mark with its number, for example "E2". It links evidence in text, charts, and lists (section 13.2).
export function EvidenceMark({ label, href, title, onOpen }: EvidenceMarkProps) {
  if (href === undefined) {
    return (
      <span className={styles.mark} title={title}>
        {label}
      </span>
    );
  }
  if (onOpen === undefined) {
    return (
      <AppLink href={href} className={styles.mark} aria-label={title} title={title}>
        {label}
      </AppLink>
    );
  }
  const open = (event: MouseEvent<HTMLAnchorElement>) => {
    if (!isPlainClick(event)) return;
    event.preventDefault();
    onOpen();
  };
  return (
    <a href={href} className={styles.mark} aria-label={title} title={title} onClick={open}>
      {label}
    </a>
  );
}
