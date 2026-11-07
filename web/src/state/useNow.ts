import { useEffect, useState } from 'react';

const TICK_MS = 60_000;

// The current time, new each minute, so that a text such as "2 hours ago" stays true while the page is open.
export function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => {
      setNow(Date.now());
    }, TICK_MS);
    return () => {
      clearInterval(timer);
    };
  }, []);
  return now;
}
