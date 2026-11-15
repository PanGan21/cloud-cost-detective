package awscostapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsauth"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const (
	// region is the region of the only endpoint of Cost Explorer outside China.
	region = "us-east-1"
	host   = "ce.us-east-1.amazonaws.com"
	// target is the header X-Amz-Target of GetCostAndUsage in the JSON 1.1 protocol.
	target = "AWSInsightsIndexService.GetCostAndUsage"
)

// errRequestLimit is the error of a request that would pass the request limit of a fetch.
var errRequestLimit error = requestLimitError{}

type requestLimitError struct{}

func (requestLimitError) Error() string { return "the fetch reached the request limit" }

// RetryableError stops the retries of the SDK. A retry would also pass the limit.
func (requestLimitError) RetryableError() bool { return false }

// The fixed shape of each request (section 5.12.11, "Request").
var (
	metrics = []string{"UnblendedCost", "AmortizedCost"}
	groupBy = []types.GroupDefinition{
		{Type: types.GroupDefinitionTypeDimension, Key: aws.String("SERVICE")},
		{Type: types.GroupDefinitionTypeDimension, Key: aws.String("LINKED_ACCOUNT")},
	}
)

// client sends GetCostAndUsage requests for the days [from, to). Its guard counts them.
type client struct {
	api   *costexplorer.Client
	host  string
	guard *transportGuard
}

// open loads the sign-in and makes the Cost Explorer client with the guards of section 5.12.11. A request can read
// only the days [from, to). tries is the number of tries of each request: the test sends one.
func (c *Connector) open(ctx context.Context, conn connectors.Connection, cfg Config, from, to time.Time, waits []time.Duration) (*client, error) {
	signIn := cfg.signIn(conn.Secret)
	awsCfg, err := awsauth.Load(ctx, signIn, region)
	if err != nil {
		return nil, err
	}
	if err := awsauth.Retrieve(ctx, awsCfg, signIn); err != nil {
		return nil, err
	}
	cl := &client{host: host}
	var endpoint *string
	if c.endpoint != "" {
		u, err := url.Parse(c.endpoint)
		if err != nil {
			return nil, domain.Errorf(domain.KindInvalid, "Correct CCD_FAKE_CLOUD_URL.", "The address of the fake cloud is not valid.")
		}
		endpoint, cl.host = aws.String(c.endpoint), u.Host
	}
	g := &transportGuard{host: cl.host, log: c.log, connection: conn.ID, limit: c.maxRequests}
	cl.guard = g
	p := permit{from: from, to: to}
	cl.api = costexplorer.NewFromConfig(awsCfg, func(o *costexplorer.Options) {
		// Only the fixed endpoint: not endpoint_url in the shared config, AWS_ENDPOINT_URL, or AWS_ENDPOINT_URL_COST_EXPLORER.
		o.BaseEndpoint = endpoint
		o.Region = region
		o.EndpointOptions.UseDualStackEndpoint = aws.DualStackEndpointStateDisabled
		o.EndpointOptions.UseFIPSEndpoint = aws.FIPSEndpointStateDisabled
		o.HTTPClient = awsauth.HTTPClient(g.wrap, c.pause)
		o.Retryer = awsauth.Retryer(waits)
		o.APIOptions = append(o.APIOptions, awsauth.Guard(p.permits, c.log, ID, conn.ID))
	})
	return cl, nil
}

// get sends one request for the days [from, to), or for the next page of it.
func (cl *client) get(ctx context.Context, from, to time.Time, page *string) (*costexplorer.GetCostAndUsageOutput, error) {
	out, err := cl.api.GetCostAndUsage(ctx, &costexplorer.GetCostAndUsageInput{
		TimePeriod:    &types.DateInterval{Start: aws.String(date(from)), End: aws.String(date(to))},
		Granularity:   types.GranularityDaily,
		Metrics:       slices.Clone(metrics),
		GroupBy:       slices.Clone(groupBy),
		NextPageToken: page,
	})
	if err != nil {
		return nil, cl.failure(ctx, err)
	}
	return out, nil
}

func date(t time.Time) string { return t.UTC().Format(time.DateOnly) }

func code(err error) string {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		return ae.ErrorCode()
	}
	return ""
}

func status(err error) int {
	var re *smithyhttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}
	return 0
}

// errNoData is the error of DataUnavailableException (section 5.12.11, test step 2). The test gives it as a warning.
var errNoData = domain.Errorf(domain.KindUpstream, "Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data.", "Cost Explorer has no data yet.")

// failure changes an error of the SDK into a text for the user. The text never has the error of the SDK.
func (cl *client) failure(ctx context.Context, err error) error {
	st, c := status(err), code(err)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errRequestLimit):
		return errRequestLimit
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError(name)
	case c == "LimitExceededException":
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Fetch again in one hour.", "Cost Explorer limits the requests now."))
	case c == "DataUnavailableException":
		return errNoData
	case c == "UnrecognizedClientException" || c == "InvalidSignatureException" || c == "InvalidClientTokenId":
		return domain.Errorf(domain.KindUpstream, "Check the access key ID and the secret access key.", "AWS refused the access key.")
	case st == http.StatusForbidden || st == http.StatusUnauthorized:
		return domain.Errorf(domain.KindUpstream, FixPolicy, "AWS refused the cost request (%d).", st)
	case st >= 500:
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "AWS had an error (%d).", st))
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, "Report this problem. One answer of AWS is more than 100 MB.", "AWS sent more than 100 MB in one answer.")
	case errors.Is(err, awsauth.ErrPause):
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "%s did not answer in 30 seconds.", cl.host))
	case retry.CertificateError(err):
		return domain.Errorf(domain.KindUpstream, "Check the network of this computer. A proxy or a firewall can change the certificate.", "The certificate of %s is not trusted.", cl.host)
	case st != 0:
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "AWS rejected the request (%d).", st)
	}
	return connectors.Transient(domain.Errorf(domain.KindUpstream, "Check the network of this computer. Then test again.", "Nothing answers at %s.", cl.host))
}

// permit is the rule of the guard middleware (section 5.12.11, AWS rules 1 and 2): only GetCostAndUsage with the
// fixed shape, with no filter, and with a period inside the days [from, to).
type permit struct{ from, to time.Time }

func (p permit) permits(op string, params any) bool {
	in, ok := params.(*costexplorer.GetCostAndUsageInput)
	if !ok || op != operation || in.TimePeriod == nil || in.Filter != nil || in.BillingViewArn != nil ||
		in.Granularity != types.GranularityDaily || !slices.Equal(in.Metrics, metrics) || len(in.GroupBy) != len(groupBy) {
		return false
	}
	for i, g := range in.GroupBy {
		if g.Type != groupBy[i].Type || aws.ToString(g.Key) != aws.ToString(groupBy[i].Key) {
			return false
		}
	}
	start, err1 := time.Parse(time.DateOnly, aws.ToString(in.TimePeriod.Start))
	end, err2 := time.Parse(time.DateOnly, aws.ToString(in.TimePeriod.End))
	return err1 == nil && err2 == nil && !start.Before(p.from) && start.Before(end) && !end.After(p.to)
}

// transportGuard is the http.RoundTripper of the guard (section 5.12.11, AWS rule 3): only POST to the path / on the
// host of Cost Explorer, with the header X-Amz-Target of GetCostAndUsage. It sends no request after limit tries, also
// retries of the SDK. requests counts the tries that got a response with any status, because AWS bills each one. A try
// that fails before a response, for example on a DNS or a connection error, does not reach AWS.
type transportGuard struct {
	next       http.RoundTripper
	host       string
	log        *slog.Logger
	connection string
	limit      int
	tries      int
	requests   int
}

func (g *transportGuard) wrap(next http.RoundTripper) http.RoundTripper {
	g.next = next
	return g
}

func (g *transportGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.URL.Host != g.host || req.URL.Path != "/" || req.URL.RawQuery != "" ||
		req.Header.Get("X-Amz-Target") != target {
		awsauth.LogBlocked(g.log, ID, g.connection, req)
		return nil, connectors.ErrBlocked
	}
	if g.tries >= g.limit {
		return nil, errRequestLimit
	}
	g.tries++
	res, err := g.next.RoundTrip(req)
	if err == nil {
		g.requests++
		awsauth.LimitBody(res, retry.MaxBody)
	}
	return res, err
}

// FixPolicy is the fix of a refused request. The CLI changes it into a command (section 9).
const FixPolicy = "Give this identity the policy of this connection. Select Show the policy, then apply it."
