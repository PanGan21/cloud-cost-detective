import { useQueryClient } from '@tanstack/react-query';
import { useDeferredValue, useId, useRef, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useBillingResources, useIdentityLinks, useUnlinkedAliases } from '../../api/queries.ts';
import type { AliasSource, IdentityChange, IdentityLink, Job, UnlinkedAlias } from '../../api/types.ts';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { useScreenTitle } from '../../components/AppShellPage.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { Option, Popover } from '../../components/Popover.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { useFormat } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { firstValue, href, useRawSearch } from '../../state/url.ts';
import { useFollowJob } from '../../state/useFollowJob.ts';
import { PatternPanel } from './PatternPanel.tsx';
import styles from './ResourceMatching.module.css';

type Tab = 'unlinked' | 'linked';

// A choice in a picker: a link to one billing resource, or "Not a billing resource".
type Choice = { method: 'manual'; resourceId: string } | { method: 'none_manual' };

function aliasKey(item: { alias_source: AliasSource; alias: string }): string {
  return `${item.alias_source}:${item.alias}`;
}

// The reason of an alias with no link in the words of the screen (section 13.5.9).
function reasonText(item: UnlinkedAlias, t: Translate): string {
  if (item.match_method === 'none_manual') return t('resources.reason.byYou');
  return item.candidates.length > 1 ? t('resources.reason.matches', { count: item.candidates.length }) : t('resources.reason.none');
}

// The Resource matching screen answers "Which metrics and inventory can the rules use?" (section 13.5.9).
export function ResourceMatchingScreen() {
  const t = useT();
  const search = useRawSearch();
  const tab: Tab = firstValue(search, 'tab') === 'linked' ? 'linked' : 'unlinked';
  const unlinked = useUnlinkedAliases();
  const links = useIdentityLinks();
  const client = useQueryClient();
  const announce = useAnnounce();
  const heading = useRef<HTMLHeadingElement>(null);
  const [undo, setUndo] = useState<{ id: number; message: string; earlier: IdentityChange[] }>();
  // The end of the undo message removes its button. Focus then goes to the heading, if it fell to the page body.
  const focusAfterUndo = useFocusAfterChange(undo);
  const [error, setError] = useState<unknown>(null);
  const [patternsOpen, setPatternsOpen] = useState(false);
  const patternButton = useRef<HTMLButtonElement>(null);
  useScreenTitle(t('resources.title'));

  const aliases = unlinked.data?.aliases ?? [];
  // "No link" decisions of the user are in the No link tab, so the Linked tab has only real links.
  const linked = (links.data?.links ?? []).filter((link) => link.match_method !== 'none' && link.match_method !== 'none_manual');

  // Each change starts matching and an analysis run. The screen follows the run, and all data loads again when it ends.
  const [jobId, setJobId] = useState<string>();
  useFollowJob(jobId);
  const refresh = async (job: Job | undefined) => {
    await client.invalidateQueries({ queryKey: keys.resources });
    void client.invalidateQueries({ queryKey: keys.coverage });
    if (job === undefined) return;
    setJobId(job.id);
    void client.invalidateQueries({ queryKey: keys.activeJobs });
  };

  // Sends the changes in one request. The answer gives the earlier state, which the undo sends back.
  const change = async (changes: IdentityChange[], message: string): Promise<boolean> => {
    setError(null);
    try {
      const result = await api.updateIdentity(changes);
      await refresh(result.job);
      setUndo({ id: Date.now(), message, earlier: result.earlier });
      return true;
    } catch (failure) {
      setError(failure);
      return false;
    }
  };

  const restore = async (earlier: IdentityChange[]) => {
    focusAfterUndo(() => heading.current);
    setUndo(undefined);
    setError(null);
    try {
      await refresh((await api.updateIdentity(earlier)).job);
      announce(t('resources.undone'));
    } catch (failure) {
      setError(failure);
    }
  };

  if (unlinked.isPending || links.isPending) {
    return (
      <div className="page">
        <AppLink href="/data">{t('importDetail.back')}</AppLink>
        <h1 className="screen-title">{t('resources.title')}</h1>
        <QueryStatus query={unlinked.isPending ? unlinked : links} />
      </div>
    );
  }
  const noData = unlinked.isSuccess && links.isSuccess && aliases.length === 0 && links.data.links.length === 0;
  return (
    <div className="page">
      <AppLink href="/data">{t('importDetail.back')}</AppLink>
      <h1 ref={heading} className="screen-title" tabIndex={-1}>
        {t('resources.title')}
      </h1>
      {unlinked.isError ? <ProblemNote error={unlinked.error} /> : null}
      {links.isError ? <ProblemNote error={links.error} /> : null}
      {noData ? (
        <p>
          {t('resources.noData')} <AppLink href="/import">{t('data.importFile')}</AppLink>
        </p>
      ) : (
        <>
          <p className={styles.answer}>{aliases.length === 0 ? t('resources.allLinked') : t('resources.answer', { count: aliases.length })}</p>
          <div className={styles.bar}>
            <nav aria-label={t('resources.tabs')} className={styles.tabs}>
              <AppLink href={href('/data/resources', {})} className={styles.tab} aria-current={tab === 'unlinked' ? 'page' : undefined}>
                {t('resources.tab.unlinked')} <span className={styles.tabCount}>{aliases.length}</span>
              </AppLink>
              <AppLink href={href('/data/resources', { tab: 'linked' })} className={styles.tab} aria-current={tab === 'linked' ? 'page' : undefined}>
                {t('resources.tab.linked')} <span className={styles.tabCount}>{linked.length}</span>
              </AppLink>
            </nav>
            <button
              ref={patternButton}
              type="button"
              className="link-button"
              aria-haspopup="dialog"
              onClick={() => {
                setPatternsOpen(true);
              }}
            >
              {t('resources.addPattern')}
            </button>
          </div>
          {tab === 'unlinked' ? (
            <UnlinkedTable aliases={aliases} onSave={change} />
          ) : (
            <LinkedTable
              links={linked}
              onUnlink={(link) =>
                void change(
                  [{ alias_source: link.alias_source, alias: link.alias, method: 'none_manual' }],
                  t('resources.unlinked', { name: link.alias }),
                )
              }
            />
          )}
        </>
      )}
      {error === null ? null : <ProblemNote error={error} />}
      {patternsOpen ? (
        <PatternPanel
          onClose={() => {
            setPatternsOpen(false);
            patternButton.current?.focus();
          }}
          onSaved={refresh}
        />
      ) : null}
      {undo === undefined ? null : (
        <UndoMessage
          key={undo.id}
          message={undo.message}
          onUndo={() => void restore(undo.earlier)}
          onTimeout={() => {
            focusAfterUndo(() => heading.current);
            setUndo(undefined);
          }}
        />
      )}
    </div>
  );
}

interface UnlinkedTableProps {
  aliases: readonly UnlinkedAlias[];
  onSave: (changes: IdentityChange[], message: string) => Promise<boolean>;
}

// A choice in a picker saves nothing, so the rows do not move. "Save links (N)" saves all choices in one request.
function UnlinkedTable({ aliases, onSave }: UnlinkedTableProps) {
  const t = useT();
  const format = useFormat();
  const [choices, setChoices] = useState<ReadonlyMap<string, Choice>>(new Map());
  const [saving, setSaving] = useState(false);
  if (aliases.length === 0) return <p>{t('resources.noUnlinked')}</p>;

  const choose = (item: UnlinkedAlias, choice: Choice | undefined) => {
    const next = new Map(choices);
    if (choice === undefined) next.delete(aliasKey(item));
    else next.set(aliasKey(item), choice);
    setChoices(next);
  };

  const save = async () => {
    if (saving || choices.size === 0) return;
    const changes: IdentityChange[] = aliases.flatMap((item) => {
      const choice = choices.get(aliasKey(item));
      if (choice === undefined) return [];
      const base = { alias_source: item.alias_source, alias: item.alias };
      return [choice.method === 'manual' ? { ...base, method: 'manual', billing_resource_id: choice.resourceId } : { ...base, method: 'none_manual' }];
    });
    const linkCount = changes.filter((item) => item.method === 'manual').length;
    setSaving(true);
    const message =
      linkCount === changes.length ? t('resources.linked', { count: linkCount }) : t('resources.saved', { count: changes.length });
    if (await onSave(changes, message)) setChoices(new Map());
    setSaving(false);
  };

  return (
    <>
      <TableFrame label={t('table.unlinked')}>
        <table className={cx('ledger stack-table', styles.table)}>
          <thead>
            <tr>
              <th scope="col">{t('resources.name')}</th>
              <th scope="col">{t('resources.source')}</th>
              <th scope="col" className="number">
                {t('resources.samples')}
              </th>
              <th scope="col">{t('resources.lastSeen')}</th>
              <th scope="col">{t('resources.reason')}</th>
              <th scope="col" className={styles.pickerCell}>
                {t('resources.billingResource')}
              </th>
            </tr>
          </thead>
          <tbody>
            {aliases.map((item) => (
              <tr key={aliasKey(item)}>
                <th scope="row" className={cx('mono', styles.name)}>
                  {item.alias}
                </th>
                <td data-label={t('resources.source')}>{t('resources.sourceName', { source: item.alias_source })}</td>
                <td data-label={t('resources.samples')} className="number">
                  {format.count(item.samples)}
                </td>
                <td data-label={t('resources.lastSeen')}>{format.utcDate(item.last_sample)}</td>
                <td data-label={t('resources.reason')}>
                  <Reason
                    item={item}
                    onUse={(resourceId) => {
                      choose(item, { method: 'manual', resourceId });
                    }}
                  />
                </td>
                <td data-label={t('resources.billingResource')} className={styles.pickerCell}>
                  <BillingPicker
                    alias={item.alias}
                    choice={choices.get(aliasKey(item))}
                    onChoose={(choice) => {
                      choose(item, choice);
                    }}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableFrame>
      <div className={styles.footer}>
        {/* aria-disabled keeps the button in the tab order, and its fixed width keeps it in place while the count changes. */}
        <button type="button" className={cx('button button-primary', styles.save)} aria-disabled={saving || choices.size === 0} onClick={() => void save()}>
          {t('resources.save', { count: choices.size })}
        </button>
      </div>
    </>
  );
}

// "Matches 2" opens the candidates. A candidate goes into the picker of the row, which saves nothing yet.
function Reason({ item, onUse }: { item: UnlinkedAlias; onUse: (resourceId: string) => void }) {
  const t = useT();
  const text = reasonText(item, t);
  if (item.candidates.length < 2 || item.match_method === 'none_manual') return <>{text}</>;
  return (
    <Popover label={text} labelClassName="link-button">
      <ul className={styles.options}>
        {item.candidates.map((candidate) => (
          <li key={candidate}>
            <Option
              className="mono"
              onChoose={() => {
                onUse(candidate);
              }}
            >
              {candidate}
            </Option>
          </li>
        ))}
      </ul>
    </Popover>
  );
}

interface BillingPickerProps {
  alias: string;
  choice: Choice | undefined;
  onChoose: (choice: Choice | undefined) => void;
}

// A picker with a search field. The resources with the largest cost of the last 30 days come first.
// The last item is "Not a billing resource".
function BillingPicker({ alias, choice, onChoose }: BillingPickerProps) {
  const t = useT();
  const searchId = useId();
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState(false);
  const deferred = useDeferredValue(search.trim());
  const resources = useBillingResources(deferred, open);
  let label = t('resources.choose');
  if (choice?.method === 'manual') label = choice.resourceId;
  if (choice?.method === 'none_manual') label = t('resources.notBilling');
  return (
    <Popover
      label={label}
      labelClassName={cx('select', styles.picker, choice?.method === 'manual' && 'mono')}
      labelAria={t('resources.pickerLabel', { name: alias })}
      onToggle={setOpen}
    >
      <div className={styles.pickerPanel}>
        <label htmlFor={searchId} className="sr-only">
          {t('resources.search')}
        </label>
        <input
          id={searchId}
          className="input"
          type="search"
          placeholder={t('resources.search')}
          value={search}
          // The panel opens for this field, so the focus goes to it.
          autoFocus
          onChange={(event) => {
            setSearch(event.target.value);
          }}
        />
        {resources.isError ? <ProblemNote error={resources.error} /> : null}
        <ul className={styles.options} aria-busy={resources.isFetching}>
          {(resources.data?.resources ?? []).map((resource) => (
            <li key={`${resource.billing_account_id}:${resource.id}`}>
              <Option
                onChoose={() => {
                  onChoose({ method: 'manual', resourceId: resource.id });
                }}
              >
                <span className={cx('mono', styles.optionId)}>{resource.id}</span>
                <span className="small-note">
                  {/* A name that equals the ID would read the ID twice. The hidden comma separates the ID from the details. */}
                  <span className="sr-only">, </span>
                  {[resource.name === resource.id ? undefined : resource.name, resource.service, resource.billing_account_id]
                    .filter((part) => part !== undefined && part !== '')
                    .join(' · ')}
                  {resource.cost_30_days.map((cost) => (
                    <span key={cost.currency}>
                      {' · '}
                      <Amount money={cost} />
                    </span>
                  ))}
                </span>
              </Option>
            </li>
          ))}
          {resources.data !== undefined && resources.data.resources.length === 0 ? <li className="small-note">{t('resources.noResults')}</li> : null}
          <li>
            <Option
              onChoose={() => {
                onChoose({ method: 'none_manual' });
              }}
            >
              {t('resources.notBilling')}
            </Option>
          </li>
          {choice === undefined ? null : (
            <li>
              <Option
                className="link-button"
                onChoose={() => {
                  onChoose(undefined);
                }}
              >
                {t('resources.clearChoice')}
              </Option>
            </li>
          )}
        </ul>
      </div>
    </Popover>
  );
}

// One row for each link, with its method. "Unlink" stores "no link", and an undo message follows.
function LinkedTable({ links, onUnlink }: { links: readonly IdentityLink[]; onUnlink: (link: IdentityLink) => void }) {
  const t = useT();
  if (links.length === 0) return <p>{t('resources.noLinked')}</p>;
  return (
    <TableFrame label={t('table.linked')}>
      <table className={cx('ledger stack-table', styles.table)}>
        <thead>
          <tr>
            <th scope="col">{t('resources.name')}</th>
            <th scope="col">{t('resources.source')}</th>
            <th scope="col">{t('resources.billingResource')}</th>
            <th scope="col">{t('resources.method')}</th>
            <th scope="col">
              <span className="sr-only">{t('resources.unlink')}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {links.map((link) => (
            <tr key={aliasKey(link)}>
              <th scope="row" className={cx('mono', styles.name)}>
                {link.alias}
              </th>
              <td data-label={t('resources.source')}>{t('resources.sourceName', { source: link.alias_source })}</td>
              <td data-label={t('resources.billingResource')} className={cx('mono', styles.name)}>
                {link.billing_resource_id}
              </td>
              <td data-label={t('resources.method')}>{t('resources.methodName', { method: link.match_method })}</td>
              <td>
                <button
                  type="button"
                  className="link-button"
                  aria-label={t('resources.unlinkLabel', { name: link.alias })}
                  onClick={() => {
                    onUnlink(link);
                  }}
                >
                  {t('resources.unlink')}
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}
