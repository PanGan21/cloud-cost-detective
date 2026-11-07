import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  type RouterHistory,
} from '@tanstack/react-router';
import { ApiError } from './api/client.ts';
import { AppShell } from './components/AppShell.tsx';
import { NotFound } from './screens/NotFound.tsx';
import { ScreenError } from './screens/ScreenError.tsx';
import { HomeScreen } from './screens/overview/HomeScreen.tsx';
import { parseSearch, scrollKey, stringifySearch } from './state/url.ts';

// A screen file can fail to load for two reasons. If the server stopped, the error says so.
// If the server runs a newer build, the file is gone: the router then reloads the page once.
function screen<Module>(load: () => Promise<Module>): () => Promise<Module> {
  return () =>
    load().catch(async (error: unknown) => {
      const reachable = await fetch('/', { method: 'HEAD', cache: 'no-store' }).then(
        () => true,
        () => false,
      );
      throw reachable ? error : new ApiError('network', 0);
    });
}

const rootRoute = createRootRoute({ component: AppShell, notFoundComponent: NotFound });

// The first screen loads with the app. The other screens load when the user opens them.
const routeTree = rootRoute.addChildren([
  createRoute({ getParentRoute: () => rootRoute, path: '/', component: HomeScreen }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/explore',
    component: lazyRouteComponent(screen(() => import('./screens/explore/ExploreScreen.tsx')), 'ExploreScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/findings',
    component: lazyRouteComponent(screen(() => import('./screens/findings/FindingsScreen.tsx')), 'FindingsScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/findings/$key',
    component: lazyRouteComponent(screen(() => import('./screens/findings/FindingDetailScreen.tsx')), 'FindingDetailScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/reports',
    component: lazyRouteComponent(screen(() => import('./screens/reports/ReportsScreen.tsx')), 'ReportsScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/data',
    component: lazyRouteComponent(screen(() => import('./screens/data/DataScreen.tsx')), 'DataScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/data/imports/$id',
    component: lazyRouteComponent(screen(() => import('./screens/data/ImportDetailScreen.tsx')), 'ImportDetailScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/data/resources',
    component: lazyRouteComponent(screen(() => import('./screens/data/ResourceMatchingScreen.tsx')), 'ResourceMatchingScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/data/connections/$id',
    component: lazyRouteComponent(screen(() => import('./screens/data/ConnectionScreen.tsx')), 'ConnectionScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/import',
    component: lazyRouteComponent(screen(() => import('./screens/import/ImportFlowScreen.tsx')), 'ImportFlowScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/settings',
    component: lazyRouteComponent(screen(() => import('./screens/settings/SettingsScreen.tsx')), 'SettingsScreen'),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: '/settings/ai-log',
    component: lazyRouteComponent(screen(() => import('./screens/settings/AiLogScreen.tsx')), 'AiLogScreen'),
  }),
]);

export function createAppRouter(history?: RouterHistory) {
  return createRouter({
    routeTree,
    parseSearch,
    stringifySearch,
    scrollRestoration: true,
    getScrollRestorationKey: scrollKey,
    defaultErrorComponent: ScreenError,
    ...(history === undefined ? {} : { history }),
  });
}

declare module '@tanstack/react-router' {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
