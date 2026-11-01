import { useQueryClient } from '@tanstack/react-query';
import { useDeferredValue, useId, useRef, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useBillingResources, useIdentityLinks, useUnlinkedAliases } from '../../api/queries.ts';
import type { AliasSource, BillingResource, IdentityChange, IdentityLink, Job, UnlinkedAlias } from '../../api/types.ts';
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

// A choice in a picker: a link to one billing resource, "Not a billing resource", or "Use automatic matching".
type Choice = { method: 'manual'; resourceId: string } | { method: 'none_manual' } | { method: 'automatic' };

// The result of a change, which "Undo" sends back.
interface Undo {
  id: number;
  message: string;
  earlier: IdentityChange[];
}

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
  // Each change has its own undo message. "Undo" ends the newest one, and the one before it shows again.
  const [undos, setUndos] = useState<readonly Undo[]>([]);
  const undo = undos.at(-1);
  const nextUndoId = useRef(0);
  // An undo in progress ignores more clicks. A failed undo keeps its message and starts its time again.
  const undoing = useRef(false);
  const [failedUndos, setFailedUndos] = useState(0);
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
      nextUndoId.current += 1;
      const id = nextUndoId.current;
      setUndos((items) => [...items, { id, message, earlier: result.earlier }]);
      return true;
    } catch (failure) {
      setError(failure);
      return false;
    }
  };

  const restore = async (item: Undo) => {
    if (undoing.current) return;
    undoing.current = true;
    setError(null);
    try {
      const { job } = await api.updateIdentity(item.earlier);
      focusAfterUndo(() => heading.current);
      setUndos((items) => items.filter((other) => other !== item));
      // An earlier undo message shows again instead, and the two never show together.
      if (undos.length === 1) announce(t('resources.undone'));
      await refresh(job);
    } catch (failure) {
      setError(failure);
      setFailedUndos((count) => count + 1);
    } finally {
      undoing.current = false;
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
              onAutomatic={(link) =>
                void change(
                  [{ alias_source: link.alias_source, alias: link.alias, method: 'automatic' }],
                  t('resources.automaticDone', { name: link.alias }),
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
          attempt={failedUndos}
          onUndo={() => void restore(undo)}
          onTimeout={() => {
            focusAfterUndo(() => heading.current);
            setUndos([]);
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
  // New data can remove rows, for example after a change in another tab. Their choices go too, so the count is true.
  const shown = new Set(aliases.map(aliasKey));
  if (Array.from(choices.keys()).some((key) => !shown.has(key))) {
    setChoices(new Map(Array.from(choices).filter(([key]) => shown.has(key))));
  }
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
      return [choice.method === 'manual' ? { ...base, method: 'manual', billing_resource_id: choice.resourceId } : { ...base, method: choice.method }];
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
                    item={item}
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
      <div className={cx(styles.footer, choices.size > 0 && styles.pending)}>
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
  item: UnlinkedAlias;
  choice: Choice | undefined;
  onChoose: (choice: Choice | undefined) => void;
}

// A picker with a search field. The candidates of an ambiguous match come first. Then the resources with the largest
// cost of the last 30 days. The last items are "Not a billing resource" and, after a decision, "Use automatic matching".
function BillingPicker({ item, choice, onChoose }: BillingPickerProps) {
  const t = useT();
  const searchId = useId();
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState(false);
  const query = search.trim();
  const deferred = useDeferredValue(query);
  const resources = useBillingResources(deferred, open);
  // Only the results of the current search can be chosen, so a fast Enter never chooses a row of an earlier search.
  const ready = resources.isError || (deferred === query && resources.data !== undefined && !resources.isPlaceholderData);
  const found = resources.data?.resources ?? [];
  const candidates = item.candidates.filter((id) => id.toLowerCase().includes(query.toLowerCase()));
  // A candidate keeps each of its rows of the results, or gets a row with only its ID.
  const rows = [
    ...candidates.flatMap((id): { id: string; resource: BillingResource | undefined }[] => {
      const matches = found.filter((resource) => resource.id === id);
      return matches.length === 0 ? [{ id, resource: undefined }] : matches.map((resource) => ({ id, resource }));
    }),
    ...found.filter((resource) => !candidates.includes(resource.id)).map((resource) => ({ id: resource.id, resource })),
  ];
  // The note compares the results of the search with their total. Candidates outside the results do not count, so the
  // note shows when the limit cut the results.
  const shown = found.length;
  let label = t('resources.choose');
  if (choice?.method === 'manual') label = choice.resourceId;
  if (choice?.method === 'none_manual') label = t('resources.notBilling');
  if (choice?.method === 'automatic') label = t('resources.automaticChosen');
  return (
    <Popover
      label={label}
      labelClassName={cx('select', styles.picker, choice?.method === 'manual' && 'mono')}
      labelAria={t('resources.pickerLabel', { name: item.alias })}
      onToggle={setOpen}
      fixedHeight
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
        <div className={styles.results}>
          {ready ? null : <p className={cx('small-note', styles.searching)}>{t('common.loading')}</p>}
          {/* The results of an earlier search keep their room while the next ones load, so the panel does not jump. */}
          <ul className={styles.options} aria-busy={!ready} inert={!ready}>
            {rows.map(({ id, resource }) => (
              <li key={`${resource?.billing_account_id ?? ''}:${id}`}>
                <Option
                  onChoose={() => {
                    onChoose({ method: 'manual', resourceId: id });
                  }}
                >
                  <span className={cx('mono', styles.optionId)}>{id}</span>
                  {resource === undefined ? null : <ResourceDetails resource={resource} />}
                </Option>
              </li>
            ))}
            {resources.data !== undefined && rows.length === 0 ? <li className="small-note">{t('resources.noResults')}</li> : null}
            {resources.data !== undefined && resources.data.total > shown ? (
              <li className="small-note">{t('resources.more', { shown, total: resources.data.total })}</li>
            ) : null}
          </ul>
        </div>
        {/* These choices stay at the bottom of the panel, so a new search does not move them. */}
        <ul className={cx(styles.options, styles.fixedOptions)} inert={!ready}>
          <li>
            <Option
              onChoose={() => {
                onChoose({ method: 'none_manual' });
              }}
            >
              {t('resources.notBilling')}
            </Option>
          </li>
          {item.match_method === 'none_manual' ? (
            <li>
              <Option
                onChoose={() => {
                  onChoose({ method: 'automatic' });
                }}
              >
                {t('resources.automatic')}
              </Option>
            </li>
          ) : null}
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

// The name, the service, the account, and the cost of the last 30 days of a billing resource.
function ResourceDetails({ resource }: { resource: BillingResource }) {
  return (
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
  );
}

interface LinkedTableProps {
  links: readonly IdentityLink[];
  onUnlink: (link: IdentityLink) => void;
  onAutomatic: (link: IdentityLink) => void;
}

// One row for each link, with its method. "Unlink" stores "no link". A link by the user also has "Use automatic
// matching", which deletes the decision. An undo message follows each change.
function LinkedTable({ links, onUnlink, onAutomatic }: LinkedTableProps) {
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
                <div className={styles.linkActions}>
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
                  {link.match_method === 'manual' ? (
                    <button
                      type="button"
                      className="link-button"
                      aria-label={t('resources.automaticLabel', { name: link.alias })}
                      onClick={() => {
                        onAutomatic(link);
                      }}
                    >
                      {t('resources.automatic')}
                    </button>
                  ) : null}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}
