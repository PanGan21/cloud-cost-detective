import { useState } from 'react';
import { explainError } from '../components/explainError.ts';
import { useT } from '../i18n/t.ts';
import { useAnnounce } from './announce.ts';

// Runs one file download at a time and says the result: the file name, or what went wrong.
export function useDownload(): { downloading: boolean; download: (start: () => Promise<string>) => Promise<void> } {
  const t = useT();
  const announce = useAnnounce();
  const [downloading, setDownloading] = useState(false);
  const download = async (start: () => Promise<string>) => {
    if (downloading) return;
    setDownloading(true);
    try {
      announce(t('records.downloaded', { name: await start() }));
    } catch (error) {
      announce(explainError(error, t).detail);
    } finally {
      setDownloading(false);
    }
  };
  return { downloading, download };
}
