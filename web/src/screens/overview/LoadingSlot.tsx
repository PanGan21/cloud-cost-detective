import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useT } from '../../i18n/t.ts';

// "Loading…" in a box of the final height of the part, so the page does not jump when the answer comes.
export function LoadingSlot({ query, className }: { query: { isPending: boolean; isError: boolean; error: unknown }; className: string | undefined }) {
  const t = useT();
  if (query.isError) return <ProblemNote error={query.error} />;
  if (!query.isPending) return null;
  return <p className={className}>{t('common.loading')}</p>;
}
