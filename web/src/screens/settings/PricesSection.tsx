import { useQueryClient } from '@tanstack/react-query';
import { useId, useRef, useState, type RefObject, type SyntheticEvent } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useCoverage, usePrices } from '../../api/queries.ts';
import type { PriceChange, UserPrice, UserPriceRequest } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { describedBy } from '../../components/describedBy.ts';
import { Drawer } from '../../components/Drawer.tsx';
import { FieldNotes } from '../../components/FieldNotes.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { compareDecimals } from '../../format/decimal.ts';
import { numberProblem } from '../../format/numberField.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { useFollowJob } from '../../state/useFollowJob.ts';
import { useSkuSuggestions } from '../../state/useSkuSuggestions.ts';
import styles from './Settings.module.css';

// The fields of the form as the user types them. Their order is the order of the focus after a save with errors.
interface Draft {
  provider: string;
  sku: string;
  region: string;
  unit: string;
  amount: string;
  currency: string;
  note: string;
}

type Field = keyof Draft;
const FIELD_ORDER: readonly Field[] = ['provider', 'sku', 'region', 'unit', 'amount', 'currency', 'note'];
type Problems = Partial<Record<Field, string>>;

// The amount shows in the number format of the user.
function draftOf(price: UserPrice | undefined, currency: string, format: Formatters): Draft {
  if (price === undefined) return { provider: '', sku: '', region: '', unit: '', amount: '', currency, note: '' };
  return {
    provider: price.provider,
    sku: price.sku_or_type,
    region: price.region_id ?? '',
    unit: price.unit,
    amount: format.inputNumber(price.amount.amount),
    currency: price.amount.currency,
    note: price.note ?? '',
  };
}

function requestOf(draft: Draft, format: Formatters): UserPriceRequest {
  const region = draft.region.trim();
  const note = draft.note.trim();
  return {
    provider: draft.provider.trim(),
    sku_or_type: draft.sku.trim(),
    unit: draft.unit.trim(),
    amount: { amount: format.readNumber(draft.amount).value ?? draft.amount.trim(), currency: draft.currency },
    ...(region === '' ? {} : { region_id: region }),
    ...(note === '' ? {} : { note }),
  };
}

function problemsOf(draft: Draft, t: Translate, format: Formatters): Problems {
  const problems: Problems = {};
  if (draft.provider.trim() === '') problems.provider = t('prices.error.provider');
  if (draft.sku.trim() === '') problems.sku = t('prices.error.sku');
  if (draft.unit.trim() === '') problems.unit = t('prices.error.unit');
  const amount = format.readNumber(draft.amount);
  // A number in another format gets its own fix. Any other text, 0, or less gets the price error.
  const amountProblem =
    amount.problem === 'grouped' || amount.problem === 'separator'
      ? numberProblem(amount, t, format)
      : amount.value === undefined || compareDecimals(amount.value, '0') <= 0
        ? t('prices.error.amount', { example: format.decimal('0.115') })
        : undefined;
  if (amountProblem !== undefined) problems.amount = amountProblem;
  if (draft.currency === '') problems.currency = t('prices.error.currency');
  return problems;
}

// Optional unit prices for savings estimates when the bill has no unit rate (section 13.5.10).
export function PricesSection() {
  const t = useT();
  const format = useFormat();
  const prices = usePrices();
  const client = useQueryClient();
  const announce = useAnnounce();
  const addButton = useRef<HTMLButtonElement>(null);
  // undefined: the panel is closed. null: the panel adds a price. A price: the panel changes it.
  const [editing, setEditing] = useState<UserPrice | null | undefined>(undefined);
  const [deleted, setDeleted] = useState<UserPrice>();
  // The end of the undo message removes its button. Focus then goes to "Add price", if it fell to the page body.
  const focusAfterUndo = useFocusAfterChange(deleted);
  const [error, setError] = useState<unknown>(null);

  // Each change starts an analysis run. The section follows the run, and all data loads again when it ends.
  const [jobId, setJobId] = useState<string>();
  useFollowJob(jobId);
  const refresh = async ({ job }: PriceChange) => {
    await client.invalidateQueries({ queryKey: keys.prices });
    if (job === undefined) return;
    setJobId(job.id);
    void client.invalidateQueries({ queryKey: keys.activeJobs });
  };

  const remove = async (price: UserPrice) => {
    setError(null);
    try {
      await refresh(await api.deletePrice(price.id));
      setDeleted(price);
    } catch (failure) {
      setError(failure);
    }
  };

  const restore = async (price: UserPrice) => {
    focusAfterUndo(() => addButton.current);
    setDeleted(undefined);
    try {
      await refresh(await api.createPrice(requestOf(draftOf(price, price.amount.currency, format), format)));
      announce(t('prices.restored', { name: price.sku_or_type }));
    } catch (failure) {
      setError(failure);
    }
  };

  return (
    <section id="prices" className="section" aria-labelledby="settings-prices">
      <div className="section-header">
        <h2 id="settings-prices" className="section-heading">
          {t('settings.prices')}
        </h2>
        <button
          ref={addButton}
          type="button"
          className="button"
          onClick={() => {
            setEditing(null);
          }}
        >
          {t('prices.add')}
        </button>
      </div>
      <p className="small-note">{t('prices.help')}</p>
      <QueryStatus query={prices} />
      {prices.data === undefined ? null : (
        <PriceTable
          prices={prices.data.prices}
          onEdit={setEditing}
          onDelete={(price) => void remove(price)}
        />
      )}
      {error === null ? null : <ProblemNote error={error} />}
      {editing === undefined ? null : (
        <PriceForm
          price={editing ?? undefined}
          onClose={() => {
            setEditing(undefined);
            addButton.current?.focus();
          }}
          onSaved={async (name, change) => {
            setEditing(undefined);
            await refresh(change);
            announce(t('prices.saved', { name }));
            addButton.current?.focus();
          }}
        />
      )}
      {deleted === undefined ? null : (
        <UndoMessage
          key={deleted.id}
          message={t('prices.deleted', { name: deleted.sku_or_type })}
          onUndo={() => void restore(deleted)}
          onTimeout={() => {
            focusAfterUndo(() => addButton.current);
            setDeleted(undefined);
          }}
        />
      )}
    </section>
  );
}

// The rows sort by provider, then SKU or type, then region, with no difference between capitals and small letters.
function sortedPrices(prices: readonly UserPrice[]): UserPrice[] {
  const compare = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true }).compare;
  return [...prices].sort(
    (a, b) => compare(a.provider, b.provider) || compare(a.sku_or_type, b.sku_or_type) || compare(a.region_id ?? '', b.region_id ?? ''),
  );
}

interface PriceTableProps {
  prices: readonly UserPrice[];
  onEdit: (price: UserPrice) => void;
  onDelete: (price: UserPrice) => void;
}

function PriceTable({ prices, onEdit, onDelete }: PriceTableProps) {
  const t = useT();
  const format = useFormat();
  if (prices.length === 0) return <p>{t('prices.empty')}</p>;
  return (
    <TableFrame label={t('table.prices')}>
      <table className="ledger stack-table">
        <thead>
          <tr>
            <th scope="col">{t('prices.provider')}</th>
            <th scope="col">{t('prices.sku')}</th>
            <th scope="col">{t('prices.region')}</th>
            <th scope="col">{t('prices.unit')}</th>
            <th scope="col" className="number">
              {t('prices.amount')}
            </th>
            <th scope="col">{t('prices.note')}</th>
            <th scope="col">
              <span className="sr-only">{t('prices.actions')}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {sortedPrices(prices).map((price) => (
            <tr key={price.id}>
              <td data-label={t('prices.provider')}>{price.provider}</td>
              <th scope="row" className="mono">
                {price.sku_or_type}
              </th>
              <td data-label={t('prices.region')}>{price.region_id ?? t('prices.anyRegion')}</td>
              <td data-label={t('prices.unit')}>{price.unit}</td>
              {/* A unit price has more decimals than an amount, so it uses the rate format. */}
              <td data-label={t('prices.amount')} className="number mono">
                {t('format.money', { number: format.rate(price.amount.amount, price.amount.currency), currency: price.amount.currency })}
              </td>
              <td data-label={t('prices.note')}>{price.note ?? '–'}</td>
              <td>
                <span className={styles.rowActions}>
                  <button
                    type="button"
                    className="link-button"
                    aria-label={t('prices.editLabel', { name: price.sku_or_type })}
                    onClick={() => {
                      onEdit(price);
                    }}
                  >
                    {t('prices.edit')}
                  </button>
                  <button
                    type="button"
                    className="link-button"
                    aria-label={t('prices.deleteLabel', { name: price.sku_or_type })}
                    onClick={() => {
                      onDelete(price);
                    }}
                  >
                    {t('common.delete')}
                  </button>
                </span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}

interface PriceFormProps {
  price: UserPrice | undefined;
  onClose: () => void;
  onSaved: (name: string, change: PriceChange) => Promise<void>;
}

// The form in a panel over the page. An error shows at its field, and a save with errors saves nothing.
function PriceForm({ price, onClose, onSaved }: PriceFormProps) {
  const t = useT();
  const format = useFormat();
  const announce = useAnnounce();
  const coverage = useCoverage().data;
  const mainCurrency = coverage?.currencies[0]?.currency ?? 'USD';
  const providers = [...new Set((coverage?.accounts ?? []).map((account) => account.provider))].sort();
  const skus = useSkuSuggestions();
  // The currencies of the workspace come first, so the usual choice is at the top of the list.
  const workspaceCurrencies = (coverage?.currencies ?? []).map((item) => item.currency);
  const currencies = [...workspaceCurrencies, ...Intl.supportedValuesOf('currency').filter((code) => !workspaceCurrencies.includes(code))];
  const firstField = useRef<HTMLInputElement>(null);
  const ids = { provider: useId(), sku: useId(), region: useId(), unit: useId(), amount: useId(), currency: useId(), note: useId() };
  const [draft, setDraft] = useState(() => draftOf(price, mainCurrency, format));
  const [shown, setShown] = useState<Problems>({});
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const set = (field: Field, value: string) => {
    setDraft({ ...draft, [field]: value });
  };

  const focusFirst = (problems: Problems) => {
    const first = FIELD_ORDER.find((field) => problems[field] !== undefined);
    if (first === undefined) return;
    document.getElementById(ids[first])?.focus();
    const problem = problems[first];
    if (problem !== undefined) announce(t('settings.notSaved', { problem }));
  };

  const submit = async (event: SyntheticEvent) => {
    event.preventDefault();
    if (saving) return;
    const problems = problemsOf(draft, t, format);
    setShown(problems);
    if (Object.keys(problems).length > 0) {
      focusFirst(problems);
      return;
    }
    setSaving(true);
    setError(null);
    const request = requestOf(draft, format);
    try {
      const change = price === undefined ? await api.createPrice(request) : await api.updatePrice(price.id, request);
      await onSaved(request.sku_or_type, change);
    } catch (failure) {
      // A second price for the same SKU, region, unit, and currency is an error of the SKU field.
      if (failure instanceof ApiError && failure.status === 409 && failure.problem !== undefined) {
        // The field says what happened and how to fix it, for example "A price exists. Edit the price that exists."
        const problems = { sku: [failure.problem.detail, failure.problem.fix].filter((text) => text !== undefined && text !== '').join(' ') };
        setShown(problems);
        focusFirst(problems);
      } else {
        setError(failure);
      }
    } finally {
      setSaving(false);
    }
  };

  const text = (
    field: Field,
    label: MessageId,
    help: MessageId,
    options: { list?: readonly string[]; mono?: boolean; inputMode?: 'decimal'; ref?: RefObject<HTMLInputElement | null> } = {},
  ) => (
    <div className={styles.field}>
      <label htmlFor={ids[field]}>{t(label)}</label>
      <input
        ref={options.ref}
        id={ids[field]}
        className={cx('input', styles.fullInput, styles.listInput, options.mono === true && 'mono')}
        type="text"
        inputMode={options.inputMode}
        list={options.list === undefined ? undefined : `${ids[field]}-list`}
        value={draft[field]}
        aria-invalid={shown[field] !== undefined}
        aria-describedby={describedBy(ids[field], shown[field])}
        onChange={(event) => {
          set(field, event.target.value);
        }}
      />
      {options.list === undefined ? null : (
        <datalist id={`${ids[field]}-list`}>
          {options.list.map((value) => (
            <option key={value} value={value} />
          ))}
        </datalist>
      )}
      <FieldNotes id={ids[field]} help={t(help, { example: format.decimal('0.115') })} problem={shown[field]} />
    </div>
  );

  return (
    <Drawer
      title={price === undefined ? t('prices.addTitle') : t('prices.editTitle', { name: price.sku_or_type })}
      onClose={onClose}
      initialFocus={firstField}
    >
      <form className={styles.form} onSubmit={(event) => void submit(event)} noValidate>
        {text('provider', 'prices.provider', 'prices.providerHelp', { list: providers, ref: firstField })}
        {text('sku', 'prices.sku', 'prices.skuHelp', { list: skus, mono: true })}
        {text('region', 'prices.region', 'prices.regionHelp', { mono: true })}
        {text('unit', 'prices.unit', 'prices.unitHelp')}
        {text('amount', 'prices.amount', 'prices.amountHelp', { inputMode: 'decimal' })}
        <div className={styles.field}>
          <label htmlFor={ids.currency}>{t('prices.currency')}</label>
          <select
            id={ids.currency}
            className="select"
            value={draft.currency}
            aria-invalid={shown.currency !== undefined}
            aria-describedby={describedBy(ids.currency, shown.currency)}
            onChange={(event) => {
              set('currency', event.target.value);
            }}
          >
            {currencies.map((code) => (
              <option key={code} value={code}>
                {code}
              </option>
            ))}
          </select>
          <FieldNotes id={ids.currency} help={t('prices.currencyHelp')} problem={shown.currency} />
        </div>
        {text('note', 'prices.note', 'prices.noteHelp')}
        {error === null ? null : <ProblemNote error={error} />}
        <div className="actions">
          <button type="submit" className="button button-primary" aria-disabled={saving}>
            {t('prices.save')}
          </button>
          <button type="button" className="button" onClick={onClose}>
            {t('common.cancel')}
          </button>
        </div>
      </form>
    </Drawer>
  );
}
