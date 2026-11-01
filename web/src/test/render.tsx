import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider, type RouterHistory } from '@tanstack/react-router';
import { render } from '@testing-library/react';
import type { ReactElement } from 'react';
import { IntlProvider } from 'react-intl';
import { Announcer } from '../components/Announcer.tsx';
import { messages } from '../i18n/messages.ts';
import { parseSearch, stringifySearch } from '../state/url.ts';

// Renders a component with the providers of the app. These are a memory router at the given path, a query
// client that does not retry, and the English catalog with en-US number formats.
// A test of the browser back button passes a browser history, because a memory history does not block it.
export function renderWithApp(
  ui: ReactElement,
  { path = '/', locale = 'en-US', history }: { path?: string; locale?: string; history?: RouterHistory } = {},
) {
  const rootRoute = createRootRoute({ component: () => ui });
  const router = createRouter({
    routeTree: rootRoute.addChildren([createRoute({ getParentRoute: () => rootRoute, path: '$' })]),
    history: history ?? createMemoryHistory({ initialEntries: [path] }),
    parseSearch,
    stringifySearch,
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <IntlProvider locale={locale} defaultLocale="en" messages={messages} timeZone="UTC">
        <Announcer>
          <RouterProvider router={router} />
        </Announcer>
      </IntlProvider>
    </QueryClientProvider>,
  );
  return { ...view, router, client };
}
