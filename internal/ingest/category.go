package ingest

import "strings"

// serviceCategories gives a FOCUS service category for words in a service
// name. The first category with a matching word wins.
var serviceCategories = []struct {
	category string
	words    []string
}{
	{"AI and Machine Learning", []string{"gpu", "machine learning", "sagemaker", "bedrock", "vertex", "inference", "vector"}},
	{"Databases", []string{"database", "sql", "rds", "dynamodb", "redis", "cache", "cosmos", "bigtable", "spanner"}},
	{"Storage", []string{"storage", "s3", "bucket", "blob", "disk", "volume", "backup", "ebs", "efs", "archive"}},
	{"Networking", []string{"transfer", "network", "cdn", "cloudfront", "dns", "route 53", "load balanc", "vpc", "nat", "gateway"}},
	{"Compute", []string{"compute", "ec2", "virtual machine", "instance", "lambda", "function", "kubernetes", "container", "fargate"}},
	{"Integration", []string{"queue", "sqs", "sns", "pub/sub", "event", "messag"}},
	{"Management and Governance", []string{"monitor", "logging", "cloudwatch", "log analytics", "config", "audit"}},
	{"Security", []string{"security", "kms", "key vault", "secret", "waf", "guard", "firewall"}},
	{"Support", []string{"support"}},
}

// serviceCategoryOf returns the category for a service name, or "Other".
func serviceCategoryOf(service string) string {
	s := strings.ToLower(service)
	for _, c := range serviceCategories {
		for _, w := range c.words {
			if strings.Contains(s, w) {
				return c.category
			}
		}
	}
	return "Other"
}
