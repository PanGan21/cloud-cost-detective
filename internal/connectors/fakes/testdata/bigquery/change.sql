SELECT invoice.month AS month, COUNT(*) AS row_count, UNIX_MICROS(MAX(export_time)) AS last_export
FROM `billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9`
WHERE _PARTITIONTIME >= TIMESTAMP(DATE_SUB(@month_start, INTERVAL 1 MONTH))
GROUP BY month