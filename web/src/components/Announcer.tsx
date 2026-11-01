import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { AnnounceContext } from '../state/announce.ts';
import styles from './Announcer.module.css';

const VISIBLE_MS = 6000;

export function Announcer({ children }: { children: ReactNode }) {
  // Each message has its own number, so a second message with the same text shows and reads again.
  const [message, setMessage] = useState({ text: '', count: 0 });
  const announce = useCallback((next: string) => {
    setMessage((current) => ({ text: next, count: current.count + 1 }));
  }, []);

  useEffect(() => {
    if (message.text === '') return;
    const timer = window.setTimeout(() => {
      setMessage((current) => ({ text: '', count: current.count }));
    }, VISIBLE_MS);
    return () => {
      window.clearTimeout(timer);
    };
  }, [message]);

  return (
    <AnnounceContext value={announce}>
      {children}
      <div role="status" aria-live="polite" className={message.text === '' ? styles.idle : styles.toast}>
        {/* A new node for each message, because a screen reader reads a live region only when its content changes. */}
        <span key={message.count}>{message.text}</span>
      </div>
    </AnnounceContext>
  );
}
