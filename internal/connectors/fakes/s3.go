package fakes

import (
	"crypto/md5"
	"embed"
	"encoding/hex"
	"encoding/xml"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/s3
var s3Data embed.FS

// S3Bucket is the bucket of the fake S3 server.
const S3Bucket = "my-billing"

// S3Modified is the LastModified of the golden data files. A golden manifest has S3Modified plus 5 minutes, because
// AWS writes the manifest of a month after its data files.
var S3Modified = time.Date(2026, 11, 2, 3, 0, 0, 0, time.UTC)

// S3Request is one request that the fake S3 server received.
type S3Request struct {
	Method, Path string
	// Operation is ListObjectsV2, GetObject, or the method and the path of another request.
	Operation     string
	Query         url.Values
	IfMatch       string
	Authorization string
}

// S3 is a fake S3 server (section 10.4, item 14). It speaks the S3 REST API in the path style for ListObjectsV2 and
// GetObject, with XML lists, pages, and continuation tokens. The objects of S3Bucket come from the golden folders in
// testdata/s3/my-billing:
//
//   - billing/ccd-focus: FOCUS 1.2 in gzip CSV, July to October 2026. September and October have two data files.
//   - billing/ccd-focus-parquet: FOCUS 1.2 in Parquet, October 2026.
//   - billing/ccd-focus-10: FOCUS 1.0 in gzip CSV, October 2026.
//   - billing/ccd-cur2: CUR 2.0 in gzip CSV, October 2026.
//   - billing/ccd-legacy: a legacy Cost and Usage Report with assembly folders, September and October 2026.
//   - billing/ccd-zip: a legacy report with ZIP files.
//   - billing/ccd-athena: a legacy report in the Parquet form for Athena.
//   - billing/ccd-new: a Data Export in the create-new mode.
//   - billing/ccd-outside: a manifest that names a file outside the export.
//
// The fake records the method, the path, and the operation of each request. A script can give an error answer, for
// example 403 AccessDenied, NoSuchBucket, a 301 with x-amz-bucket-region, or a 503 before a 200.
type S3 struct {
	Server *httptest.Server

	mu       sync.Mutex
	objects  map[string]s3Object
	requests []S3Request
	failures []S3Failure // the answers of the next requests
	always   *S3Failure  // the answer of each request
	pageSize int
	afterGet map[string]func(*S3)
}

type s3Object struct {
	body     []byte
	etag     string
	modified time.Time
}

// S3Failure is a scripted error answer.
type S3Failure struct {
	Status int
	Code   string      // the S3 error code, for example AccessDenied
	Header http.Header // more headers, for example x-amz-bucket-region
}

// NewS3 starts the fake server with the golden objects. The test stops it at its end.
func NewS3(t testing.TB) *S3 {
	s := &S3{objects: map[string]s3Object{}, pageSize: 1000, afterGet: map[string]func(*S3){}}
	root := "testdata/s3/" + S3Bucket
	err := fs.WalkDir(s3Data, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := s3Data.ReadFile(p)
		if err != nil {
			return err
		}
		modified := S3Modified
		if strings.HasSuffix(p, "Manifest.json") {
			modified = modified.Add(5 * time.Minute)
		}
		s.objects[strings.TrimPrefix(p, root+"/")] = s3Object{body: b, etag: s3ETag(b), modified: modified}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Server.Close)
	return s
}

func s3ETag(b []byte) string {
	sum := md5.Sum(b)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// SetObject adds or replaces an object. Its ETag is the MD5 of the body, as for an upload in one part.
func (s *S3) SetObject(key string, body []byte, modified time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = s3Object{body: body, etag: s3ETag(body), modified: modified}
}

// Touch gives an object a new ETag and a new LastModified with the same bytes, as AWS does when it writes the same
// data again.
func (s *S3) Touch(key string, modified time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.objects[key]
	o.modified = modified
	o.etag = `"` + strconv.FormatInt(modified.UnixNano(), 16) + `"`
	s.objects[key] = o
}

// RemoveObject removes an object, for example to give a missing data file.
func (s *S3) RemoveObject(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
}

// Object returns the body of an object, or nil.
func (s *S3) Object(key string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.objects[key].body
}

// ETag returns the ETag of an object.
func (s *S3) ETag(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.objects[key].etag
}

// Keys returns the keys under a prefix, sorted.
func (s *S3) Keys(prefix string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for k := range s.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

// SetPageSize sets the largest number of keys of one list page, to test pages.
func (s *S3) SetPageSize(n int) { s.mu.Lock(); s.pageSize = n; s.mu.Unlock() }

// FailNext gives these answers to the next requests, for example a 503 before a 200.
func (s *S3) FailNext(f ...S3Failure) { s.mu.Lock(); s.failures = f; s.mu.Unlock() }

// FailAll gives this answer to each request. nil gives the normal answers again.
func (s *S3) FailAll(f *S3Failure) { s.mu.Lock(); s.always = f; s.mu.Unlock() }

// AfterGet runs fn after the answer of the next GetObject of the key, for example to change a manifest during the read.
func (s *S3) AfterGet(key string, fn func(*S3)) { s.mu.Lock(); s.afterGet[key] = fn; s.mu.Unlock() }

// Requests returns the recorded requests.
func (s *S3) Requests() []S3Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Operations returns the set of the operations of the recorded requests, for example "GET ListObjectsV2".
func (s *S3) Operations() map[string]bool {
	out := map[string]bool{}
	for _, r := range s.Requests() {
		out[r.Method+" "+r.Operation] = true
	}
	return out
}

// ClearRequests forgets the recorded requests.
func (s *S3) ClearRequests() { s.mu.Lock(); s.requests = nil; s.mu.Unlock() }

func (s *S3) serve(w http.ResponseWriter, r *http.Request) {
	bucketPath := "/" + S3Bucket
	key, isObject := strings.CutPrefix(r.URL.Path, bucketPath+"/")
	op := r.Method + " " + r.URL.Path
	switch {
	case (r.URL.Path == bucketPath || r.URL.Path == bucketPath+"/") && r.URL.Query().Get("list-type") == "2":
		op, isObject = "ListObjectsV2", false
	case isObject && r.Method == http.MethodGet && key != "" && len(r.URL.Query()) <= 1:
		op = "GetObject"
	}
	s.mu.Lock()
	s.requests = append(s.requests, S3Request{
		Method: r.Method, Path: r.URL.Path, Operation: op, Query: r.URL.Query(),
		IfMatch: r.Header.Get("If-Match"), Authorization: r.Header.Get("Authorization"),
	})
	failure := s.always
	if len(s.failures) > 0 {
		failure = &s.failures[0]
		s.failures = s.failures[1:]
	}
	s.mu.Unlock()
	switch {
	case failure != nil:
		writeS3Error(w, *failure)
	case !strings.HasPrefix(r.URL.Path, bucketPath+"/") && r.URL.Path != bucketPath:
		writeS3Error(w, S3Failure{Status: http.StatusNotFound, Code: "NoSuchBucket"})
	case op == "ListObjectsV2":
		s.list(w, r.URL.Query())
	case op == "GetObject":
		s.get(w, r, key)
	default:
		writeS3Error(w, S3Failure{Status: http.StatusMethodNotAllowed, Code: "MethodNotAllowed"})
	}
}

func (s *S3) get(w http.ResponseWriter, r *http.Request, key string) {
	s.mu.Lock()
	o, ok := s.objects[key]
	after := s.afterGet[key]
	delete(s.afterGet, key)
	s.mu.Unlock()
	switch {
	case !ok:
		writeS3Error(w, S3Failure{Status: http.StatusNotFound, Code: "NoSuchKey"})
		return
	case r.Header.Get("If-Match") != "" && r.Header.Get("If-Match") != o.etag:
		writeS3Error(w, S3Failure{Status: http.StatusPreconditionFailed, Code: "PreconditionFailed"})
		return
	}
	w.Header().Set("ETag", o.etag)
	w.Header().Set("Last-Modified", o.modified.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Length", strconv.Itoa(len(o.body)))
	w.Header().Set("Content-Type", "application/octet-stream")
	// A write error means that the client went away, and the test sees that on its side.
	_, _ = w.Write(o.body)
	if after != nil {
		after(s)
	}
}

type s3ListResult struct {
	XMLName               xml.Name         `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListBucketResult"`
	Name                  string           `xml:"Name"`
	Prefix                string           `xml:"Prefix"`
	Delimiter             string           `xml:"Delimiter,omitempty"`
	MaxKeys               int              `xml:"MaxKeys"`
	KeyCount              int              `xml:"KeyCount"`
	IsTruncated           bool             `xml:"IsTruncated"`
	ContinuationToken     string           `xml:"ContinuationToken,omitempty"`
	NextContinuationToken string           `xml:"NextContinuationToken,omitempty"`
	Contents              []s3Content      `xml:"Contents"`
	CommonPrefixes        []s3CommonPrefix `xml:"CommonPrefixes"`
}

type s3Content struct {
	Key          string `xml:"Key"`
	LastModified string `xml:"LastModified"`
	ETag         string `xml:"ETag"`
	Size         int    `xml:"Size"`
	StorageClass string `xml:"StorageClass"`
}

type s3CommonPrefix struct {
	Prefix string `xml:"Prefix"`
}

// list answers ListObjectsV2. The entries are the keys and the common prefixes in key order. The continuation token
// is the number of the first entry of the next page.
func (s *S3) list(w http.ResponseWriter, q url.Values) {
	prefix, delimiter := q.Get("prefix"), q.Get("delimiter")
	s.mu.Lock()
	type entry struct {
		name   string
		object *s3Object
	}
	var entries []entry
	seen := map[string]bool{}
	for k, o := range s.objects {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		if delimiter != "" {
			if i := strings.Index(k[len(prefix):], delimiter); i >= 0 {
				p := k[:len(prefix)+i+len(delimiter)]
				if !seen[p] {
					seen[p] = true
					entries = append(entries, entry{name: p})
				}
				continue
			}
		}
		entries = append(entries, entry{name: k, object: &o})
	}
	pageSize := s.pageSize
	s.mu.Unlock()
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.name, b.name) })
	if m, err := strconv.Atoi(q.Get("max-keys")); err == nil && m > 0 && m < pageSize {
		pageSize = m
	}
	start, _ := strconv.Atoi(q.Get("continuation-token"))
	start = min(max(start, 0), len(entries))
	end := min(start+pageSize, len(entries))
	res := s3ListResult{Name: S3Bucket, Prefix: prefix, Delimiter: delimiter, MaxKeys: pageSize, KeyCount: end - start, ContinuationToken: q.Get("continuation-token")}
	for _, e := range entries[start:end] {
		if e.object == nil {
			res.CommonPrefixes = append(res.CommonPrefixes, s3CommonPrefix{Prefix: e.name})
			continue
		}
		res.Contents = append(res.Contents, s3Content{
			Key: e.name, LastModified: e.object.modified.UTC().Format("2006-01-02T15:04:05.000Z"),
			ETag: e.object.etag, Size: len(e.object.body), StorageClass: "STANDARD",
		})
	}
	if end < len(entries) {
		res.IsTruncated, res.NextContinuationToken = true, strconv.Itoa(end)
	}
	writeS3XML(w, http.StatusOK, res)
}

type s3Error struct {
	XMLName   xml.Name `xml:"Error"`
	Code      string   `xml:"Code"`
	Message   string   `xml:"Message"`
	Region    string   `xml:"Region,omitempty"`
	RequestID string   `xml:"RequestId"`
}

func writeS3Error(w http.ResponseWriter, f S3Failure) {
	for k, v := range f.Header {
		w.Header()[k] = v
	}
	writeS3XML(w, f.Status, s3Error{Code: f.Code, Message: "scripted error", Region: f.Header.Get("x-amz-bucket-region"), RequestID: "FAKE"})
}

func writeS3XML(w http.ResponseWriter, status int, v any) {
	b, err := xml.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = w.Write(append([]byte(xml.Header), b...))
}
