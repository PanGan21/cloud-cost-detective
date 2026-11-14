package bigquery

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// header is the header row of the file of a month: the columns of the month query (section 5.12.7).
var header = []string{
	"ChargePeriodStart", "ChargePeriodEnd", "BilledCost", "BillingCurrency", "ServiceName", "ProviderName",
	"BillingAccountId", "SubAccountId", "ResourceId", "RegionId", "SkuId", "ConsumedQuantity", "ConsumedUnit",
	"ChargeCategory", "BillingPeriodStart", "Tags",
}

// columnName is the rule of a BigQuery column name. The partition column comes from the schema and goes into the
// query text, so it must not contain other SQL.
var columnName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,299}$`)

// table is what the connector knows of the table after tables.get.
type table struct {
	ref      TableRef
	location string
	// partition is the partition column, and partitionType is TIMESTAMP or DATE.
	partition, partitionType string
	detailed                 bool // the table has the column resource
}

// changeQuery gives the row count and the newest export_time of each invoice month (section 5.12.7, request 2).
func (t table) changeQuery() string {
	return "SELECT invoice.month AS month, COUNT(*) AS row_count, UNIX_MICROS(MAX(export_time)) AS last_export\n" +
		"FROM `" + t.ref.String() + "`\n" +
		"WHERE " + t.partitionFilter() + "\n" +
		"GROUP BY month"
}

// partitionFilter reads the partitions from one month before @month_start, a DATE.
func (t table) partitionFilter() string {
	return t.partition + " >= " + t.partitionValue("DATE_SUB(@month_start, INTERVAL 1 MONTH)")
}

// monthPartitionFilter also stops before the partitions of the second month after @month_start. Google closes the
// invoice of a month in the first days of the next month, so no later partition has rows of that invoice month.
func (t table) monthPartitionFilter() string {
	return t.partitionFilter() + " AND " + t.partition + " < " + t.partitionValue("DATE_ADD(@month_start, INTERVAL 2 MONTH)")
}

// partitionValue is a DATE expression for the partition column. A TIMESTAMP column needs the value as a TIMESTAMP.
func (t table) partitionValue(date string) string {
	if t.partitionType == "DATE" {
		return date
	}
	return "TIMESTAMP(" + date + ")"
}

// monthQuery gives the rows of one invoice month in the generic billing format, with one credit row for each item
// of credits (section 5.12.7, request 3). The amounts go through NUMERIC, so the text has no exponent.
func (t table) monthQuery() string {
	from := "FROM `" + t.ref.String() + "`"
	where := "WHERE invoice.month = @month AND " + t.monthPartitionFilter()
	usage := t.selectList(
		"CAST(CAST(cost AS NUMERIC) AS STRING)",
		"CAST(CAST(usage.amount AS NUMERIC) AS STRING)", "usage.unit",
		"CASE cost_type WHEN 'regular' THEN 'usage' WHEN 'tax' THEN 'tax' ELSE 'adjustment' END")
	credit := t.selectList(
		"CAST(CAST(credit.amount AS NUMERIC) AS STRING)",
		"CAST(NULL AS STRING)", "CAST(NULL AS STRING)",
		"'credit'")
	return "SELECT * FROM (\n" +
		"SELECT " + usage + "\n" + from + "\n" + where + "\n" +
		"UNION ALL\n" +
		"SELECT " + credit + "\n" + from + ", UNNEST(credits) AS credit\n" + where + "\n" +
		")\nORDER BY " + strings.Join(header, ", ")
}

// selectList is the output columns in the order of header.
func (t table) selectList(cost, quantity, unit, category string) string {
	resource := "CAST(NULL AS STRING)"
	if t.detailed {
		resource = "resource.name"
	}
	values := []string{
		"FORMAT_TIMESTAMP('%Y-%m-%dT%H:%M:%E6SZ', usage_start_time, 'UTC')",
		"FORMAT_TIMESTAMP('%Y-%m-%dT%H:%M:%E6SZ', usage_end_time, 'UTC')",
		cost,
		"currency",
		"service.description",
		"'Google Cloud'",
		"billing_account_id",
		"project.id",
		resource,
		"location.region",
		"sku.id",
		quantity,
		unit,
		category,
		"FORMAT_DATE('%Y-%m-%d', PARSE_DATE('%Y%m', invoice.month))",
		"TO_JSON_STRING(JSON_OBJECT(ARRAY(SELECT key FROM UNNEST(labels) WITH OFFSET o ORDER BY o), ARRAY(SELECT value FROM UNNEST(labels) WITH OFFSET o ORDER BY o)))",
	}
	cols := make([]string, len(values))
	for i, v := range values {
		cols[i] = v + " AS " + header[i]
	}
	return strings.Join(cols, ",\n  ")
}

// queryRequest is the body of jobs.query. It has only the fields of section 5.12.7, request 4.
type queryRequest struct {
	Query              string           `json:"query"`
	UseLegacySQL       bool             `json:"useLegacySql"`
	ParameterMode      string           `json:"parameterMode"`
	QueryParameters    []queryParameter `json:"queryParameters"`
	Location           string           `json:"location"`
	MaxResults         int              `json:"maxResults"`
	TimeoutMs          int              `json:"timeoutMs"`
	RequestID          string           `json:"requestId"`
	DryRun             bool             `json:"dryRun"`
	MaximumBytesBilled string           `json:"maximumBytesBilled"`
}

type queryParameter struct {
	Name          string `json:"name"`
	ParameterType struct {
		Type string `json:"type"`
	} `json:"parameterType"`
	ParameterValue struct {
		Value string `json:"value"`
	} `json:"parameterValue"`
}

func parameter(name, typ, value string) queryParameter {
	var p queryParameter
	p.Name, p.ParameterType.Type, p.ParameterValue.Value = name, typ, value
	return p
}

// monthStart is the parameter @month_start: the first day of a month.
func monthStart(month time.Time) queryParameter {
	return parameter("month_start", "DATE", month.Format("2006-01-02"))
}

// changeRequest is the change query for the watched months from oldest.
func (t table) changeRequest(oldest time.Time, limit int64) queryRequest {
	return t.request(t.changeQuery(), limit, monthStart(oldest))
}

// monthRequest is the month query of one month.
func (t table) monthRequest(month time.Time, limit int64) queryRequest {
	return t.request(t.monthQuery(), limit, parameter("month", "STRING", month.Format("200601")), monthStart(month))
}

func (t table) request(query string, limit int64, params ...queryParameter) queryRequest {
	return queryRequest{
		Query: query, ParameterMode: "NAMED", QueryParameters: params, Location: t.location,
		MaxResults: pageRows, TimeoutMs: waitMs, MaximumBytesBilled: fmt.Sprint(limit),
	}
}

// queryAnswer is the answer of jobs.query and of getQueryResults. Each value of a row is a string or null.
type queryAnswer struct {
	JobReference struct {
		JobID    string `json:"jobId"`
		Location string `json:"location"`
	} `json:"jobReference"`
	JobComplete         bool   `json:"jobComplete"`
	PageToken           string `json:"pageToken"`
	TotalBytesProcessed string `json:"totalBytesProcessed"`
	Rows                []struct {
		F []struct {
			V *string `json:"v"`
		} `json:"f"`
	} `json:"rows"`
}
