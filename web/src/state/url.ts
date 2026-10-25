import { useLocation, useRouter } from '@tanstack/react-router';
import { useCallback } from 'react';

// All URL state is plain text in the query string, so that people can read, bookmark, and share it.
export type RawSearch = Record<string, string | string[]>;

export function parseSearch(searchStr: string): RawSearch {
  const params = new URLSearchParams(searchStr);
  const search: RawSearch = {};
  for (const key of new Set(params.keys())) {
    const values = params.getAll(key);
    search[key] = values.length === 1 ? (values[0] ?? '') : values;
  }
  return search;
}

export function stringifySearch(search: Record<string, unknown>): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(search)) {
    const values: unknown[] = Array.isArray(value) ? value : [value];
    for (const item of values) {
      if (typeof item === 'string' && item !== '') params.append(key, item);
    }
  }
  const text = params.toString();
  return text === '' ? '' : `?${text}`;
}

export function href(pathname: string, search: RawSearch = {}): string {
  return `${pathname}${stringifySearch(search)}`;
}

export function firstValue(search: RawSearch, key: string): string | undefined {
  const value = search[key];
  return Array.isArray(value) ? value[0] : value;
}

export function allValues(search: RawSearch, key: string): string[] {
  const value = search[key];
  if (value === undefined) return [];
  return Array.isArray(value) ? value : [value];
}

export function withParam(search: RawSearch, key: string, value: string | undefined): RawSearch {
  const next = { ...search };
  if (value === undefined) {
    // eslint-disable-next-line @typescript-eslint/no-dynamic-delete -- the search is a plain record of URL parameters
    delete next[key];
  } else {
    next[key] = value;
  }
  return next;
}

export function useRawSearch(): RawSearch {
  return useLocation({ select: (location) => location.search as RawSearch });
}

export function usePathname(): string {
  return useLocation({ select: (location) => location.pathname });
}

export function useGo(): (target: string, options?: { replace?: boolean }) => void {
  const router = useRouter();
  return useCallback(
    (target, options) => {
      if (options?.replace === true) {
        router.history.replace(target);
      } else {
        router.history.push(target);
      }
    },
    [router],
  );
}

// An overlay entry keeps the scroll key of the page under it. Thus the page does not scroll when the overlay opens or closes.
export function scrollKey(location: { href: string; state: object }): string {
  const state = location.state as { scrollKey?: unknown; __TSR_key?: unknown };
  if (typeof state.scrollKey === 'string') return state.scrollKey;
  return typeof state.__TSR_key === 'string' ? state.__TSR_key : location.href;
}

// Opens or closes an overlay that lives in the URL, such as ?records= or ?job=. Each open adds a
// history entry, so the browser back button closes the overlay.
export function useOverlayParam(key: string): {
  value: string | undefined;
  hrefFor: (value: string) => string;
  open: (value: string) => void;
  close: () => void;
} {
  const search = useRawSearch();
  const pathname = usePathname();
  const router = useRouter();
  const value = firstValue(search, key);
  const hrefFor = useCallback((next: string) => href(pathname, withParam(search, key, next)), [pathname, search, key]);
  const open = useCallback(
    (next: string) => {
      router.history.push(hrefFor(next), {
        overlay: key,
        scrollKey: scrollKey(router.history.location),
      });
    },
    [router, hrefFor, key],
  );
  const close = useCallback(() => {
    const state = router.history.location.state as { overlay?: unknown };
    if (state.overlay === key && router.history.canGoBack()) {
      router.history.back();
      return;
    }
    router.history.replace(href(pathname, withParam(search, key, undefined)), {
      scrollKey: scrollKey(router.history.location),
    });
  }, [router, pathname, search, key]);
  return { value, hrefFor, open, close };
}
