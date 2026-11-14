SELECT * FROM (
SELECT FORMAT_TIMESTAMP('%Y-%m-%dT%H:%M:%E6SZ', usage_start_time, 'UTC') AS ChargePeriodStart,
  FORMAT_TIMESTAMP('%Y-%m-%dT%H:%M:%E6SZ', usage_end_time, 'UTC') AS ChargePeriodEnd,
  CAST(CAST(cost AS NUMERIC) AS STRING) AS BilledCost,
  currency AS BillingCurrency,
  service.description AS ServiceName,
  'Google Cloud' AS ProviderName,
  billing_account_id AS BillingAccountId,
  project.id AS SubAccountId,
  CAST(NULL AS STRING) AS ResourceId,
  location.region AS RegionId,
  sku.id AS SkuId,
  CAST(CAST(usage.amount AS NUMERIC) AS STRING) AS ConsumedQuantity,
  usage.unit AS ConsumedUnit,
  CASE cost_type WHEN 'regular' THEN 'usage' WHEN 'tax' THEN 'tax' ELSE 'adjustment' END AS ChargeCategory,
  FORMAT_DATE('%Y-%m-%d', PARSE_DATE('%Y%m', invoice.month)) AS BillingPeriodStart,
  TO_JSON_STRING(JSON_OBJECT(ARRAY(SELECT key FROM UNNEST(labels) WITH OFFSET o ORDER BY o), ARRAY(SELECT value FROM UNNEST(labels) WITH OFFSET o ORDER BY o))) AS Tags
FROM `billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9`
WHERE invoice.month = @month AND _PARTITIONTIME >= TIMESTAMP(DATE_SUB(@month_start, INTERVAL 1 MONTH)) AND _PARTITIONTIME < TIMESTAMP(DATE_ADD(@month_start, INTERVAL 2 MONTH))
UNION ALL
SELECT FORMAT_TIMESTAMP('%Y-%m-%dT%H:%M:%E6SZ', usage_start_time, 'UTC') AS ChargePeriodStart,
  FORMAT_TIMESTAMP('%Y-%m-%dT%H:%M:%E6SZ', usage_end_time, 'UTC') AS ChargePeriodEnd,
  CAST(CAST(credit.amount AS NUMERIC) AS STRING) AS BilledCost,
  currency AS BillingCurrency,
  service.description AS ServiceName,
  'Google Cloud' AS ProviderName,
  billing_account_id AS BillingAccountId,
  project.id AS SubAccountId,
  CAST(NULL AS STRING) AS ResourceId,
  location.region AS RegionId,
  sku.id AS SkuId,
  CAST(NULL AS STRING) AS ConsumedQuantity,
  CAST(NULL AS STRING) AS ConsumedUnit,
  'credit' AS ChargeCategory,
  FORMAT_DATE('%Y-%m-%d', PARSE_DATE('%Y%m', invoice.month)) AS BillingPeriodStart,
  TO_JSON_STRING(JSON_OBJECT(ARRAY(SELECT key FROM UNNEST(labels) WITH OFFSET o ORDER BY o), ARRAY(SELECT value FROM UNNEST(labels) WITH OFFSET o ORDER BY o))) AS Tags
FROM `billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9`, UNNEST(credits) AS credit
WHERE invoice.month = @month AND _PARTITIONTIME >= TIMESTAMP(DATE_SUB(@month_start, INTERVAL 1 MONTH)) AND _PARTITIONTIME < TIMESTAMP(DATE_ADD(@month_start, INTERVAL 2 MONTH))
)
ORDER BY ChargePeriodStart, ChargePeriodEnd, BilledCost, BillingCurrency, ServiceName, ProviderName, BillingAccountId, SubAccountId, ResourceId, RegionId, SkuId, ConsumedQuantity, ConsumedUnit, ChargeCategory, BillingPeriodStart, Tags