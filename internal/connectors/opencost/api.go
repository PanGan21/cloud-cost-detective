package opencost

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/cockroachdb/apd/v3"
)

// unallocated is the controller of the pods with no controller in OpenCost.
const unallocated = "__unallocated__"

// unmounted is each aggregate property of the persistent volumes with no pod in OpenCost.
const unmounted = "__unmounted__"

// answer is an answer of GET /allocation: a list of allocation sets, one for each step.
type answer struct {
	Code int                      `json:"code"`
	Data []map[string]*allocation `json:"data"`
}

// allocation holds the fields of an OpenCost allocation that the connector uses.
// The numbers stay text, so that the sums have no floating-point error.
type allocation struct {
	Name       string `json:"name"`
	Properties struct {
		Cluster        string            `json:"cluster"`
		Namespace      string            `json:"namespace"`
		ControllerKind string            `json:"controllerKind"`
		Controller     string            `json:"controller"`
		Labels         map[string]string `json:"labels"`
	} `json:"properties"`

	CPUCoreRequestAverage json.Number `json:"cpuCoreRequestAverage"`
	CPUCoreUsageAverage   json.Number `json:"cpuCoreUsageAverage"`
	RAMByteRequestAverage json.Number `json:"ramByteRequestAverage"`
	RAMByteUsageAverage   json.Number `json:"ramByteUsageAverage"`

	CPUCoreHours               json.Number `json:"cpuCoreHours"`
	CPUCost                    json.Number `json:"cpuCost"`
	CPUCostAdjustment          json.Number `json:"cpuCostAdjustment"`
	RAMByteHours               json.Number `json:"ramByteHours"`
	RAMCost                    json.Number `json:"ramCost"`
	RAMCostAdjustment          json.Number `json:"ramCostAdjustment"`
	GPUHours                   json.Number `json:"gpuHours"`
	GPUCost                    json.Number `json:"gpuCost"`
	GPUCostAdjustment          json.Number `json:"gpuCostAdjustment"`
	PVByteHours                json.Number `json:"pvByteHours"`
	PVCost                     json.Number `json:"pvCost"`
	PVCostAdjustment           json.Number `json:"pvCostAdjustment"`
	NetworkCost                json.Number `json:"networkCost"`
	NetworkCostAdjustment      json.Number `json:"networkCostAdjustment"`
	LoadBalancerCost           json.Number `json:"loadBalancerCost"`
	LoadBalancerCostAdjustment json.Number `json:"loadBalancerCostAdjustment"`
}

// workload is the workload ID of section 5.9.7: <cluster>/<namespace>/<controller kind>/<controller name>.
func (a *allocation) workload() string {
	p := a.Properties
	return p.Cluster + "/" + a.namespace() + "/" + a.or(p.ControllerKind) + "/" + a.controller()
}

// cluster is the cluster ID. With aggregate=cluster, the name is the cluster ID.
func (a *allocation) cluster() string {
	if a.Properties.Cluster != "" {
		return a.Properties.Cluster
	}
	return a.Name
}

// namespace is empty only for an allocation of persistent volumes with no pod, which has no namespace property.
func (a *allocation) namespace() string {
	if a.Properties.Namespace == "" && a.unmounted() {
		return unmounted
	}
	return a.Properties.Namespace
}

func (a *allocation) controller() string { return a.or(a.Properties.Controller) }

// notWorkload reports whether the allocation holds the pods with no controller, or the volumes with no pod.
// They are not one workload.
func (a *allocation) notWorkload() bool {
	c := a.controller()
	return c == unallocated || c == unmounted
}

// unmounted reports whether the allocation holds the persistent volumes with no pod.
func (a *allocation) unmounted() bool { return strings.HasSuffix(a.Name, "/"+unmounted) }

// or gives the name of OpenCost for an empty property.
func (a *allocation) or(s string) string {
	switch {
	case s != "":
		return s
	case a.unmounted():
		return unmounted
	}
	return unallocated
}

var errNotOpenCost = domain.Errorf(domain.KindUpstream, "Check that the address is the address of the OpenCost API, for example http://127.0.0.1:9003.", "The answer is not an answer of the OpenCost allocation API.")

// allocations sends one GET /allocation and returns the allocations of all sets, sorted by workload ID.
func allocations(ctx context.Context, cl *httpclient.Client, q url.Values) ([]*allocation, error) {
	body, err := cl.Get(ctx, "/allocation", q)
	if err != nil {
		return nil, err
	}
	var a answer
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err := d.Decode(&a); err != nil || a.Code != 200 {
		return nil, errNotOpenCost
	}
	var out []*allocation
	for _, set := range a.Data {
		for _, al := range set {
			if al != nil {
				out = append(out, al)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].workload() < out[j].workload() })
	return out, nil
}

// number reads a JSON number of OpenCost. An absent number is 0.
func number(n json.Number) (domain.Decimal, error) {
	var d domain.Decimal
	if n == "" {
		return d, nil
	}
	if _, _, err := d.SetString(n.String()); err != nil || d.Form != apd.Finite {
		return d, errNotOpenCost
	}
	return d, nil
}

// plain is the text of a number with no exponent and no zeros at the end.
func plain(d domain.Decimal) string {
	var r domain.Decimal
	r.Reduce(&d.Decimal)
	return r.String()
}
