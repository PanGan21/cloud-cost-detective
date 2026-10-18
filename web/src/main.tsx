import '@fontsource-variable/atkinson-hyperlegible-next';
import '@fontsource-variable/atkinson-hyperlegible-mono';
import './styles/tokens.css';
import './styles/base.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { takeAccessTokenFromUrl } from './api/client.ts';
import { createQueryClient } from './api/queries.ts';
import { App } from './App.tsx';
import { restoreReturnPath } from './components/returnPath.ts';
import { createAppRouter } from './router.tsx';

const root = document.getElementById('root');
if (root === null) {
  throw new Error('The page has no element with the ID "root".');
}

takeAccessTokenFromUrl();
restoreReturnPath();

createRoot(root).render(
  <StrictMode>
    <App router={createAppRouter()} queryClient={createQueryClient()} />
  </StrictMode>,
);
