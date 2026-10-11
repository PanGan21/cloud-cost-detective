import { createRootRoute, createRoute, createRouter, type RouterHistory } from '@tanstack/react-router';
import { AppShell } from './components/AppShell.tsx';
import { DataScreen } from './screens/data/DataScreen.tsx';
import { ImportDetailScreen } from './screens/data/ImportDetailScreen.tsx';
import { ExploreScreen } from './screens/explore/ExploreScreen.tsx';
import { ImportFlowScreen } from './screens/import/ImportFlowScreen.tsx';
import { NotFound } from './screens/NotFound.tsx';
import { HomeScreen } from './screens/overview/HomeScreen.tsx';
import { SettingsScreen } from './screens/settings/SettingsScreen.tsx';
import { parseSearch, stringifySearch } from './state/url.ts';

const rootRoute = createRootRoute({ component: AppShell, notFoundComponent: NotFound });

const routeTree = rootRoute.addChildren([
  createRoute({ getParentRoute: () => rootRoute, path: '/', component: HomeScreen }),
  createRoute({ getParentRoute: () => rootRoute, path: '/explore', component: ExploreScreen }),
  createRoute({ getParentRoute: () => rootRoute, path: '/data', component: DataScreen }),
  createRoute({ getParentRoute: () => rootRoute, path: '/data/imports/$id', component: ImportDetailScreen }),
  createRoute({ getParentRoute: () => rootRoute, path: '/import', component: ImportFlowScreen }),
  createRoute({ getParentRoute: () => rootRoute, path: '/settings', component: SettingsScreen }),
]);

export function createAppRouter(history?: RouterHistory) {
  return createRouter({
    routeTree,
    parseSearch,
    stringifySearch,
    scrollRestoration: true,
    ...(history === undefined ? {} : { history }),
  });
}

declare module '@tanstack/react-router' {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
