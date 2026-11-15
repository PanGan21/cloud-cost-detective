package awsexport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsauth"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// pageSize is the number of keys of one list page.
const pageSize = 1000

// errChanged is the error of a month that AWS changed during the read (section 5.12.5, "Read of a month").
var errChanged = errors.New("the export changed during the read")

// object is one item of a list: the list gives the key, the ETag, the size, and LastModified, so the connector
// needs no HeadObject.
type object struct {
	Key          string
	ETag         string
	Size         int64
	LastModified time.Time
}

// store sends the two S3 operations of the connector to one bucket and export path.
type store struct {
	api    *s3.Client
	bucket string
	path   string // the export path, with a slash at the end
	region string
	host   string // the host of the requests, for the texts
}

// open loads the sign-in and makes the S3 client with the settings of section 5.12.5 ("Client") and the guards of
// section 5.12.8.
func (c *Connector) open(ctx context.Context, conn connectors.Connection, cfg Config) (*store, error) {
	signIn := cfg.signIn(conn.Secret)
	awsCfg, err := awsauth.Load(ctx, signIn, cfg.Region)
	if err != nil {
		return nil, err
	}
	if err := awsauth.Retrieve(ctx, awsCfg, signIn); err != nil {
		return nil, err
	}
	s := &store{bucket: cfg.Bucket, path: cfg.exportPath(), region: cfg.Region}
	// The certificate of the virtual host does not cover a bucket name with a dot.
	pathStyle := strings.Contains(cfg.Bucket, ".")
	var endpoint *string
	s.host = cfg.Bucket + ".s3." + cfg.Region + ".amazonaws.com"
	if pathStyle {
		s.host = "s3." + cfg.Region + ".amazonaws.com"
	}
	if c.endpoint != "" {
		u, err := url.Parse(c.endpoint)
		if err != nil {
			return nil, domain.Errorf(domain.KindInvalid, "Correct CCD_FAKE_CLOUD_URL.", "The address of the fake cloud is not valid.")
		}
		endpoint, pathStyle, s.host = aws.String(c.endpoint), true, u.Host
	}
	g := &transportGuard{store: s, pathStyle: pathStyle, log: c.log, connection: conn.ID}
	s.api = s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		// Only the fields of the connection decide where the requests go: not endpoint_url in the shared config,
		// AWS_ENDPOINT_URL, or AWS_ENDPOINT_URL_S3.
		o.BaseEndpoint = endpoint
		o.Region = cfg.Region
		o.UsePathStyle = pathStyle
		o.UseAccelerate = false
		o.EndpointOptions.UseDualStackEndpoint = aws.DualStackEndpointStateDisabled
		o.EndpointOptions.UseFIPSEndpoint = aws.FIPSEndpointStateDisabled
		o.DisableS3ExpressSessionAuth = aws.Bool(true)
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		o.HTTPClient = awsauth.HTTPClient(g.wrap, c.pause)
		o.Retryer = awsauth.Retryer(c.waits)
		o.APIOptions = append(o.APIOptions, awsauth.Guard(s.permits, c.log, ID, conn.ID))
	})
	return s, nil
}

// address is the S3 address of a folder, for example s3://my-billing/billing/ccd-focus/.
func (s *store) address() string { return "s3://" + s.bucket + "/" + s.path }

// list returns the objects and the common prefixes under prefix. An empty delimiter lists all keys under prefix.
// max is the largest number of objects, or 0 for all pages.
func (s *store) list(ctx context.Context, prefix, delimiter string, max int) ([]object, []string, error) {
	in := &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), Prefix: aws.String(prefix), MaxKeys: aws.Int32(pageSize)}
	if delimiter != "" {
		in.Delimiter = aws.String(delimiter)
	}
	var objects []object
	var prefixes []string
	for {
		out, err := s.api.ListObjectsV2(ctx, in)
		if err != nil {
			return nil, nil, s.failure(ctx, err)
		}
		for _, o := range out.Contents {
			objects = append(objects, object{Key: aws.ToString(o.Key), ETag: aws.ToString(o.ETag), Size: aws.ToInt64(o.Size), LastModified: aws.ToTime(o.LastModified)})
		}
		for _, p := range out.CommonPrefixes {
			prefixes = append(prefixes, aws.ToString(p.Prefix))
		}
		if !aws.ToBool(out.IsTruncated) || aws.ToString(out.NextContinuationToken) == "" || (max > 0 && len(objects) >= max) {
			return objects, prefixes, nil
		}
		in.ContinuationToken = out.NextContinuationToken
	}
}

// find returns the object with the key, from a list of the key.
func (s *store) find(ctx context.Context, key string) (object, bool, error) {
	objects, _, err := s.list(ctx, key, "", 0)
	if err != nil {
		return object{}, false, err
	}
	for _, o := range objects {
		if o.Key == key {
			return o, true, nil
		}
	}
	return object{}, false, nil
}

// get reads an object with If-Match and the listed ETag. A 412 answer or NoSuchKey gives errChanged.
func (s *store) get(ctx context.Context, o object) (io.ReadCloser, error) {
	out, err := s.api.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(o.Key), IfMatch: aws.String(o.ETag)})
	if err != nil {
		if status(err) == http.StatusPreconditionFailed || code(err) == "NoSuchKey" || code(err) == "PreconditionFailed" {
			return nil, errChanged
		}
		return nil, s.failure(ctx, err)
	}
	return out.Body, nil
}

// readAll reads a small object, for example a manifest, with the body limit of 100 MB.
func (s *store) readAll(ctx context.Context, o object) ([]byte, error) {
	body, err := s.get(ctx, o)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, retry.MaxBody+1))
	if err != nil {
		return nil, s.failure(ctx, err)
	}
	if len(b) > retry.MaxBody {
		return nil, s.failure(ctx, retry.ErrTooLarge)
	}
	return b, nil
}

func status(err error) int {
	var re *smithyhttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}
	return 0
}

func code(err error) string {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		return ae.ErrorCode()
	}
	return ""
}

// bucketRegion returns the header x-amz-bucket-region of an error answer.
func bucketRegion(err error) string {
	var re *smithyhttp.ResponseError
	if errors.As(err, &re) && re.Response != nil {
		return re.Response.Header.Get("x-amz-bucket-region")
	}
	return ""
}

// failure changes an error of the SDK into a text of section 5.12.5. The text never has the error of the SDK,
// because it has the URL and the answer.
func (s *store) failure(ctx context.Context, err error) error {
	if _, ok := domain.AsError(err); ok {
		return err
	}
	st, c := status(err), code(err)
	region := bucketRegion(err)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError(name)
	case (st == http.StatusMovedPermanently || c == "AuthorizationHeaderMalformed" || c == "PermanentRedirect") && region != "":
		return domain.Errorf(domain.KindUpstream, FixRegion+region+".", "The bucket %s is in %s.", s.bucket, region)
	case c == "InvalidAccessKeyId" || c == "SignatureDoesNotMatch":
		return domain.Errorf(domain.KindUpstream, "Check the access key ID and the secret access key.", "AWS refused the access key.")
	case st == http.StatusForbidden:
		return domain.Errorf(domain.KindUpstream, FixReadPolicy, "AWS refused the list of %s (403).", s.address())
	case c == "NoSuchBucket":
		return domain.Errorf(domain.KindUpstream, "Check the name of the bucket.", "The bucket %s does not exist.", s.bucket)
	case st >= 500:
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "AWS had an error (%d).", st))
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, "Report this problem. One answer of AWS is more than 100 MB.", "AWS sent more than 100 MB in one answer.")
	case errors.Is(err, awsauth.ErrPause):
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "%s did not answer in 30 seconds.", s.host))
	case retry.CertificateError(err):
		return domain.Errorf(domain.KindUpstream, "Check the network of this computer. A proxy or a firewall can change the certificate.", "The certificate of %s is not trusted.", s.host)
	case st != 0:
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "AWS rejected the request (%d).", st)
	}
	return connectors.Transient(domain.Errorf(domain.KindUpstream, "Check the network of this computer. Then test again.", "Nothing answers at %s.", s.host))
}

// permits is the rule of the guard middleware (section 5.12.8, AWS rules 2 and 3).
func (s *store) permits(op string, params any) bool {
	switch in := params.(type) {
	case *s3.ListObjectsV2Input:
		return op == opList && aws.ToString(in.Bucket) == s.bucket && strings.HasPrefix(aws.ToString(in.Prefix), s.path)
	case *s3.GetObjectInput:
		return op == opGet && aws.ToString(in.Bucket) == s.bucket && strings.HasPrefix(aws.ToString(in.Key), s.path) &&
			aws.ToString(in.IfMatch) != ""
	}
	return false
}

// transportGuard is the http.RoundTripper of the guard (section 5.12.8, AWS rule 4). It permits only GET on the host
// of the bucket: a list of the bucket under the export path, or a read of a key under the export path.
type transportGuard struct {
	next       http.RoundTripper
	store      *store
	pathStyle  bool
	log        *slog.Logger
	connection string
}

func (g *transportGuard) wrap(next http.RoundTripper) http.RoundTripper {
	g.next = next
	return g
}

// listParams are the query parameters of ListObjectsV2.
var listParams = map[string]bool{"list-type": true, "prefix": true, "delimiter": true, "continuation-token": true, "max-keys": true, "x-id": true}

func (g *transportGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	list, ok := g.permits(req)
	if !ok {
		g.log.Warn("operation blocked", "connector", ID, "connection", g.connection, "method", req.Method, "path", req.URL.Path)
		return nil, connectors.ErrBlocked
	}
	res, err := g.next.RoundTrip(req)
	if err == nil && list {
		awsauth.LimitBody(res, retry.MaxBody)
	}
	return res, err
}

// permits reports whether the request is allowed, and whether it is a list.
func (g *transportGuard) permits(req *http.Request) (list, ok bool) {
	u := req.URL
	if req.Method != http.MethodGet || u.Host != g.store.host || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") ||
		!clean(u.Path) || !clean(u.EscapedPath()) {
		return false, false
	}
	p := u.Path
	if g.pathStyle {
		rest, found := strings.CutPrefix(p, "/"+g.store.bucket)
		if !found || (rest != "" && !strings.HasPrefix(rest, "/")) {
			return false, false
		}
		p = rest
	}
	q := u.Query()
	if p == "" || p == "/" {
		for k := range q {
			if !listParams[k] {
				return false, false
			}
		}
		return true, q.Get("list-type") == "2" && strings.HasPrefix(q.Get("prefix"), g.store.path) && xID(q, opList)
	}
	key := strings.TrimPrefix(p, "/")
	for k := range q {
		if k != "x-id" {
			return false, false
		}
	}
	return false, strings.HasPrefix(key, g.store.path) && xID(q, opGet)
}

// clean reports whether path.Clean does not change the path (section 5.9.5, rule 1). Thus no dot segment and no
// empty segment leaves the computer, also in the bucket part of a path-style request.
func clean(p string) bool {
	return p == "" || path.Clean(p) == p
}

// xID reports whether the parameter x-id is absent or names the operation.
func xID(q url.Values, op string) bool {
	v, ok := q["x-id"]
	return !ok || (len(v) == 1 && v[0] == op)
}

// Fixes that the CLI changes into a command (section 9).
const (
	// FixRegion starts the fix of a bucket in another region. The region follows it.
	FixRegion     = "Change the region to "
	FixReadPolicy = "Give this identity the read policy. Select Show the policy, then apply it."
)
