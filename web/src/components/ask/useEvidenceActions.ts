import type { AiEvidence } from '../../api/types.ts';
import { encodeRecordsTarget } from '../../state/records.ts';
import { href, useGo, useOverlayParam } from '../../state/url.ts';
import { queryTarget } from '../../screens/findings/evidence.ts';
import { findingHref } from '../../screens/findings/findingText.ts';

export interface EvidenceActions {
  // Opens the records of an E-ID or the page of an F-ID. Undefined when the item has nothing to open.
  openerFor: (item: AiEvidence) => (() => void) | undefined;
}

// On wide screens, the panel stays open next to a finding that an F-link opens (section 13.7).
const WIDE_LAYOUT = '(min-width: 1024px)';

// An E-link opens its records in the records drawer above the panel. An F-link opens the finding.
export function useEvidenceActions(): EvidenceActions {
  const records = useOverlayParam('records');
  const go = useGo();
  return {
    openerFor: (item: AiEvidence) => {
      if (item.finding_key !== undefined && item.finding_key !== '') {
        const key = item.finding_key;
        return () => {
          const wide = typeof window.matchMedia === 'function' && window.matchMedia(WIDE_LAYOUT).matches;
          go(href(findingHref(key), wide ? { ask: '1' } : {}));
        };
      }
      const target = item.query_ref === undefined ? undefined : queryTarget(item.query_ref, null, item.value === undefined ? [] : [item.value], item.label);
      if (target === undefined) return undefined;
      return () => {
        records.open(encodeRecordsTarget(target));
      };
    },
  };
}

