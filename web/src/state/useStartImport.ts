import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '../api/client.ts';
import { api, uploadImport } from '../api/endpoints.ts';
import { keys, useSettings } from '../api/queries.ts';
import type { ReceiveResult } from '../api/types.ts';
import { useT } from '../i18n/t.ts';
import { href, useGo } from './url.ts';

export const ACCEPTED_EXTENSIONS = ['.csv', '.csv.gz', '.parquet'] as const;

export type StartState =
  | { status: 'idle' }
  | { status: 'sending'; name: string; fraction: number | null }
  | { status: 'error'; error: unknown };

function localProblem(status: number, detail: string, fix: string): ApiError {
  return new ApiError('problem', status, { type: 'about:blank', title: detail, status, detail, fix });
}

// Sends a file or a local path to the server and opens the import flow at the next step.
export function useStartImport(): {
  state: StartState;
  upload: (file: File) => Promise<void>;
  fromPath: (path: string) => Promise<void>;
} {
  const t = useT();
  const go = useGo();
  const client = useQueryClient();
  const settings = useSettings();
  const [state, setState] = useState<StartState>({ status: 'idle' });

  const open = (result: ReceiveResult) => {
    client.setQueryData(keys.import(result.import.id), result.import);
    void client.invalidateQueries({ queryKey: keys.imports });
    setState({ status: 'idle' });
    const param = result.outcome === 'already_imported' ? 'duplicate' : 'id';
    go(href('/import', { [param]: result.import.id }));
  };

  const upload = async (file: File) => {
    const name = file.name.toLowerCase();
    if (!ACCEPTED_EXTENSIONS.some((extension) => name.endsWith(extension))) {
      setState({ status: 'error', error: localProblem(415, t('start.wrongType', { name: file.name }), t('start.wrongTypeFix')) });
      return;
    }
    const limit = settings.data?.upload_limit_bytes;
    if (limit !== undefined && file.size > limit) {
      setState({ status: 'error', error: localProblem(413, t('start.tooLarge', { name: file.name }), t('start.tooLargeFix')) });
      return;
    }
    setState({ status: 'sending', name: file.name, fraction: 0 });
    try {
      open(
        await uploadImport(file, (fraction) => {
          setState({ status: 'sending', name: file.name, fraction });
        }),
      );
    } catch (error) {
      setState({ status: 'error', error });
    }
  };

  const fromPath = async (path: string) => {
    setState({ status: 'sending', name: path, fraction: null });
    try {
      open(await api.importFromPath(path));
    } catch (error) {
      setState({ status: 'error', error });
    }
  };

  return { state, upload, fromPath };
}
