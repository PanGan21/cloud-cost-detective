import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { AnnounceContext } from '../state/announce.ts';
import styles from './Announcer.module.css';

const VISIBLE_MS = 6000;

export function Announcer({ children }: { children: ReactNode }) {
  const [message, setMessage] = useState('');
  const announce = useCallback((next: string) => {
    setMessage(next);
  }, []);

  useEffect(() => {
    if (message === '') return;
    const timer = window.setTimeout(() => {
      setMessage('');
    }, VISIBLE_MS);
    return () => {
      window.clearTimeout(timer);
    };
  }, [message]);

  return (
    <AnnounceContext value={announce}>
      {children}
      <div role="status" aria-live="polite" className={message === '' ? 'sr-only' : styles.toast}>
        {message}
      </div>
    </AnnounceContext>
  );
}
