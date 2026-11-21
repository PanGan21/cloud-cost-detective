package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	connectorv1 "github.com/PanGan21/cloud-cost-detective/proto/connector/v1"
)

// GRPCPlugin is the go-plugin plugin of a connector program. The program side sets Impl. The tool side leaves it
// nil and gets a connectorv1.ConnectorClient from Dispense.
type GRPCPlugin struct {
	plugin.NetRPCUnsupportedPlugin
	Impl Connector
}

func (p *GRPCPlugin) GRPCServer(_ *plugin.GRPCBroker, s *grpc.Server) error {
	connectorv1.RegisterConnectorServer(s, &server{impl: p.Impl})
	return nil
}

func (p *GRPCPlugin) GRPCClient(_ context.Context, _ *plugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return connectorv1.NewConnectorClient(c), nil
}

// server changes the gRPC messages to the Go types of the SDK and back.
type server struct {
	connectorv1.UnimplementedConnectorServer
	impl Connector
}

func (s *server) Info(ctx context.Context, _ *connectorv1.InfoRequest) (*connectorv1.InfoResponse, error) {
	info, err := s.impl.Info(ctx)
	if err != nil {
		return nil, err
	}
	out := &connectorv1.InfoResponse{
		Name: info.Name, Description: info.Description, TargetField: info.TargetField,
		DefaultIntervalHours: int32(info.DefaultIntervalHours),
	}
	for _, f := range info.Fields {
		field := &connectorv1.Field{
			Name: f.Name, Label: f.Label, Type: f.Type, Help: f.Help, Required: f.Required, Options: f.Options,
			Min: int32(f.Min), Max: int32(f.Max),
		}
		if f.Default != nil {
			b, err := json.Marshal(f.Default)
			if err != nil {
				return nil, fmt.Errorf("the default of the field %s is not valid JSON: %w", f.Name, err)
			}
			field.DefaultJson = string(b)
		}
		out.Fields = append(out.Fields, field)
	}
	return out, nil
}

func (s *server) Test(ctx context.Context, req *connectorv1.TestRequest) (*connectorv1.TestResponse, error) {
	result, err := s.impl.Test(ctx, TestRequest{Config: req.ConfigJson, Secret: req.Secret})
	if err != nil {
		return nil, err
	}
	out := &connectorv1.TestResponse{}
	for _, l := range result.Lines {
		out.Lines = append(out.Lines, &connectorv1.TestLine{State: l.State, Text: l.Text, Fix: l.Fix, Field: l.Field, Transient: l.Transient})
	}
	return out, nil
}

func (s *server) Fetch(ctx context.Context, req *connectorv1.FetchRequest) (*connectorv1.FetchResponse, error) {
	result, err := s.impl.Fetch(ctx, FetchRequest{
		Config: req.ConfigJson, Secret: req.Secret, From: fromUnix(req.FromUnix), To: fromUnix(req.ToUnix),
		State: req.StateJson, Dir: req.Dir,
	})
	if err != nil {
		return nil, err
	}
	out := &connectorv1.FetchResponse{StateJson: result.State, Notes: result.Notes}
	if !result.FetchedTo.IsZero() {
		out.FetchedToUnix = result.FetchedTo.Unix()
	}
	for _, f := range result.Files {
		out.Files = append(out.Files, &connectorv1.SourceFile{Kind: f.Kind, Path: f.Path, Rows: f.Rows})
	}
	return out, nil
}

// fromUnix gives the zero time for 0.
func fromUnix(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}
