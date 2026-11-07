package kubernetes

import (
	"context"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/sourcefile"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const (
	pageSize   = 500
	maxObjects = 100_000
)

var inventoryHeader = []string{"ResourceId", "ResourceType", "ObservedAt", "State", "AttachedTo", "Size", "SizeUnit", "InstanceType", "Labels"}

// Fetch lists the nodes and the persistent volumes and writes one inventory file (section 5.9.8).
func (k *Connector) Fetch(ctx context.Context, c connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	start := k.now().UTC().Truncate(time.Second)
	cfg, err := ParseConfig(c.Config)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	cl, err := loadCluster(cfg)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	cs, err := k.clients(cl, c.ID)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	nodes, err := listAll(ctx, "nodes", func(o metav1.ListOptions) ([]corev1.Node, string, error) {
		l, err := cs.core.Nodes().List(ctx, o)
		if err != nil {
			return nil, "", problem(ctx, err, cl.host, "Nodes")
		}
		return l.Items, l.Continue, nil
	})
	if err != nil {
		return connectors.FetchResult{}, err
	}
	volumes, err := listAll(ctx, "persistent volumes", func(o metav1.ListOptions) ([]corev1.PersistentVolume, string, error) {
		l, err := cs.core.PersistentVolumes().List(ctx, o)
		if err != nil {
			return nil, "", problem(ctx, err, cl.host, "Persistent volumes")
		}
		return l.Items, l.Continue, nil
	})
	if err != nil {
		return connectors.FetchResult{}, err
	}
	w, err := sourcefile.Create(req.Dir, ID, start, domain.KindInventory, inventoryHeader)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if err := w.Write(inventoryRows(nodes, volumes, start)); err != nil {
		w.Discard()
		return connectors.FetchResult{}, err
	}
	f, ok, err := w.Close()
	if err != nil || !ok {
		return connectors.FetchResult{}, err
	}
	return connectors.FetchResult{Files: []connectors.SourceFile{f}}, nil
}

// listAll reads all pages of one type, with pages of 500 objects and the continue token of the previous page.
func listAll[T any](ctx context.Context, what string, list func(metav1.ListOptions) ([]T, string, error)) ([]T, error) {
	var all []T
	opts := metav1.ListOptions{Limit: pageSize}
	for {
		items, next, err := list(opts)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if len(all) > maxObjects {
			return nil, domain.Errorf(domain.KindUpstream, "Report this problem. The tool supports at most 100,000 objects of one type.", "The cluster has more than 100,000 %s.", what)
		}
		if next == "" {
			return all, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		opts.Continue = next
	}
}

// inventoryRows maps the nodes and the volumes to generic inventory rows (section 5.9.8).
func inventoryRows(nodes []corev1.Node, volumes []corev1.PersistentVolume, observed time.Time) [][]string {
	at := observed.Format(time.RFC3339)
	rows := make([][]string, 0, len(nodes)+len(volumes))
	for _, n := range nodes {
		rows = append(rows, []string{nodeID(n), nodeType(n), at, nodeState(n), "", "", "", n.Labels["node.kubernetes.io/instance-type"], ""})
	}
	for _, v := range volumes {
		size, unit := "", ""
		if q, ok := v.Spec.Capacity[corev1.ResourceStorage]; ok {
			size, unit = strconv.FormatInt(q.Value(), 10), "B"
		}
		rows = append(rows, []string{volumeID(v), "volume", at, strings.ToLower(string(v.Status.Phase)), attachedTo(v, nodes), size, unit, "", ""})
	}
	return rows
}

// nodeID is the instance ID from spec.providerID, for example i-0abc12 from aws:///us-east-1a/i-0abc12.
func nodeID(n corev1.Node) string {
	p := n.Spec.ProviderID
	if rest, ok := strings.CutPrefix(p, "azure://"); ok && rest != "" {
		return rest
	}
	if id := p[strings.LastIndex(p, "/")+1:]; id != "" {
		return id
	}
	return n.Name
}

func nodeType(n corev1.Node) string {
	for _, gpu := range []corev1.ResourceName{"nvidia.com/gpu", "amd.com/gpu"} {
		if q, ok := n.Status.Allocatable[gpu]; ok && q.Sign() > 0 {
			return "gpu_node"
		}
	}
	return "instance"
}

func nodeState(n corev1.Node) string {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
			return "ready"
		}
	}
	return "not_ready"
}

// awsVolumeID is the part of spec.awsElasticBlockStore.volumeID after the last "/", or empty.
func awsVolumeID(v corev1.PersistentVolume) string {
	if v.Spec.AWSElasticBlockStore == nil {
		return ""
	}
	id := v.Spec.AWSElasticBlockStore.VolumeID
	return id[strings.LastIndex(id, "/")+1:]
}

func volumeID(v corev1.PersistentVolume) string {
	if v.Spec.CSI != nil && v.Spec.CSI.VolumeHandle != "" {
		return v.Spec.CSI.VolumeHandle
	}
	if id := awsVolumeID(v); id != "" {
		return id
	}
	return v.Name
}

// attachedTo is the ID of the node whose status.volumesAttached lists the volume, or empty.
func attachedTo(v corev1.PersistentVolume, nodes []corev1.Node) string {
	var suffixes []string
	switch {
	case v.Spec.CSI != nil && v.Spec.CSI.VolumeHandle != "":
		suffixes = []string{"^" + v.Spec.CSI.VolumeHandle}
	case awsVolumeID(v) != "":
		// After the CSI migration, the node lists an in-tree volume with the name of the CSI driver.
		suffixes = []string{"/" + awsVolumeID(v), "^" + awsVolumeID(v)}
	default:
		return ""
	}
	for _, n := range nodes {
		for _, a := range n.Status.VolumesAttached {
			for _, suffix := range suffixes {
				if strings.HasSuffix(string(a.Name), suffix) {
					return nodeID(n)
				}
			}
		}
	}
	return ""
}
