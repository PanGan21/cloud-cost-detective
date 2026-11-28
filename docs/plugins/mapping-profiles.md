# Mapping profiles

A mapping profile tells the tool which column of a file holds which field. The tool has built-in profiles for the generic format, FOCUS, the AWS Cost and Usage Report, AWS CUR 2.0, and the Google Cloud billing export. A mapping plugin adds a profile for another format, for example the billing CSV of a smaller cloud provider.

A mapping plugin is data. It runs no code, so it needs no enable. All workspaces get the profile at once.

## Tutorial: add a profile for the Acme cloud

The repository has the example plugin [acme_billing](https://github.com/PanGan21/cloud-cost-detective/tree/master/examples/plugins/acme_billing). It reads a billing CSV of a made-up cloud, Acme, with these columns:

```csv title="acme.csv"
--8<-- "examples/plugins/acme_billing/testdata/acme.csv"
```

### Step 1: write the profile

Make a folder `acme_billing` with the file `plugin.yaml`:

```yaml title="acme_billing/plugin.yaml"
--8<-- "examples/plugins/acme_billing/plugin.yaml"
```

Each item of `fields` maps one field of the [generic billing format](../reference/file-formats.md#billing-format) to a column of the file. `constant` sets one value for all rows. The Acme file has no provider column, so the profile sets `ProviderName` to `Acme`.

!!! tip "Start from a mapping that you made in the UI"
    Import one file in the UI and match the columns in the import flow. Type a name in **Save as profile**. Then export the profile:

    ```bash
    ccd mappings list
    ccd mappings export ID acme-profile.yaml
    ```

    The exported file has the keys of `profile`. Put its content under `profile:` in `plugin.yaml`.

### Step 2: install the plugin

```bash
ccd plugins install acme_billing
```

```text
Installed acme_billing 1.0.0 (Mapping profile). Imports can use the profile Acme billing now.
```

A mapping plugin is one file, so you can also install the file: `ccd plugins install acme_billing/plugin.yaml`.

### Step 3: import a file

```bash
ccd import acme.csv
```

```text
Imported acme.csv: 4 new rows, 0 already in the workspace, 0 changed, 0 rejected.
```

The tool selects the profile because the file has all its columns. To select the profile yourself, add `--mapping "Acme billing"`. In the UI, the import flow shows "From the plugin acme_billing" next to the name of the profile.

`ccd mappings list` shows the profile with the ID `custom.acme_billing`:

```text
ID                   NAME                         VERSION  FROM                     TIME ZONE
...
custom.acme_billing  Acme billing                 1        the plugin acme_billing  UTC
```

## Profile keys

| Key | Rules |
|---|---|
| `name` | The name of the profile. It must be different from the name of each other profile. The comparison ignores case. |
| `kind` | `billing`, `metrics`, or `inventory`. The default is `billing`. |
| `source_time_zone` | The IANA time zone of the dates of the file, for example `UTC` or `America/Los_Angeles`. |
| `fields` | One item for each field (below). |
| `tag_aliases` | Aliases for tag keys, for example `environment: env`. |
| `remove_tag_prefix` | One more prefix that the tool removes from tag keys, for example `user_`. |
| `decimal_separator` | `point` or `comma`. The default is `point`. With `comma`, the tool reads `5,41` as 5.41. |
| `tax_service_name` | The service name of each row with the charge category `tax`, for example `Tax`. |

Each item of `fields` has these keys:

| Key | Rules |
|---|---|
| `field` | The field of the generic format, for example `BilledCost`. See [File formats](../reference/file-formats.md). |
| `columns` | The source columns. Two or more columns join with `separator`. |
| `separator` | The text between joined columns. |
| `constant` | One value for all rows, in place of `columns`. |
| `date_format` | The `strptime` format of a date field, for example `%d/%m/%Y`. With no format, the tool reads ISO 8601. |
| `column_prefix` | Only for `Tags`: each column whose name starts with this prefix holds one tag, for example `label_team` with the prefix `label_`. |
| `values` | Only with `columns`: changes each source value into another value, for example `Tax` into `tax`. A source value that is not in the list is empty. |

The install checks the profile. A profile with a problem is not installed, for example "profile: the field BilledCost has no column."

## Change or remove a plugin profile

You cannot change or delete a plugin profile in the UI. Change `plugin.yaml`, then install it again with `ccd plugins install --replace acme_billing`.

`ccd plugins remove acme_billing` deletes the profile. Each import keeps its own copy of the mapping, so the imports do not change.
