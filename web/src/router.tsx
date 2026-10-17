import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  type RouterHistory,
} from '@tanstack/react-router';
import { AppShell } from './components/AppShell.tsx';
import { NotFound } from './screens/NotFound.tsx';
import { HomeScreen } from './screens/overview/HomeScreen.tsx';
import { parseSearch, stringifySearch } from './state/url.ts';

const rootRoute = createRootRoute({ component: AppShell, notFoundComponent: NotFound });

// The first screen loads with the app. The other screens load when the user opens them.
const routeTree = rootRoute.addChildren([
  createRoute({ getParentRoute: () => rootRoute, path: '/', component: HomeScreen }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/explore',
    component: lazyRouteComponent(() => import('./screens/explore/ExploreScreen.tsx'), 'ExploreScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/findings',
    component: lazyRouteComponent(() => import('./screens/findings/FindingsScreen.tsx'), 'FindingsScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/findings/$key',
    component: lazyRouteComponent(() => import('./screens/findings/FindingDetailScreen.tsx'), 'FindingDetailScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/data',
    component: lazyRouteComponent(() => import('./screens/data/DataScreen.tsx'), 'DataScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/data/imports/$id',
    component: lazyRouteComponent(() => import('./screens/data/ImportDetailScreen.tsx'), 'ImportDetailScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/import',
    component: lazyRouteComponent(() => import('./screens/import/ImportFlowScreen.tsx'), 'ImportFlowScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/settings',
    component: lazyRouteComponent(() => import('./screens/settings/SettingsScreen.tsx'), 'SettingsScreen'),
  }),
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
