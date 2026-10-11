import { useWorkspace } from '../../api/queries.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useT } from '../../i18n/t.ts';
import { FirstStart } from './FirstStart.tsx';
import { Overview } from './Overview.tsx';

// "/" is the Overview, or First start when the workspace has no import yet.
export function HomeScreen() {
  const t = useT();
  const workspace = useWorkspace();
  if (workspace.isPending) return <p className="page">{t('common.loading')}</p>;
  if (workspace.isError) {
    return (
      <div className="page">
        <ProblemNote error={workspace.error} title={t('home.error')} />
      </div>
    );
  }
  return workspace.data.empty ? <FirstStart localPathImports={workspace.data.local_path_imports} /> : <Overview />;
}
