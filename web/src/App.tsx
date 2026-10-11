import { QueryClientProvider, type QueryClient } from '@tanstack/react-query';
import { RouterProvider } from '@tanstack/react-router';
import { Announcer } from './components/Announcer.tsx';
import { IntlRoot } from './i18n/IntlRoot.tsx';
import type { createAppRouter } from './router.tsx';

export function App({ router, queryClient }: { router: ReturnType<typeof createAppRouter>; queryClient: QueryClient }) {
  return (
    <QueryClientProvider client={queryClient}>
      <IntlRoot>
        <Announcer>
          <RouterProvider router={router} />
        </Announcer>
      </IntlRoot>
    </QueryClientProvider>
  );
}
