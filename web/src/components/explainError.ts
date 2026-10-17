import { ApiError } from '../api/client.ts';
import type { Translate } from '../i18n/t.ts';

interface Explanation {
  detail: string;
  fix: string | undefined;
}

export function explainError(error: unknown, t: Translate): Explanation {
  if (error instanceof ApiError) {
    if (error.kind === 'network') return { detail: t('problem.network'), fix: t('problem.networkFix') };
    if (error.status === 401) return { detail: t('problem.expired'), fix: t('problem.expiredFix') };
    if (error.problem !== undefined) return { detail: error.problem.detail, fix: error.problem.fix };
    return { detail: t('problem.unreadable', { status: error.status }), fix: t('problem.unreadableFix') };
  }
  return { detail: error instanceof Error ? error.message : String(error), fix: t('problem.unexpectedFix') };
}
