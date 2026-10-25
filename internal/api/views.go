package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// SavedView is a named Explore query.
type SavedView struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Query     map[string]any `json:"query" doc:"The Explore query as the UI keeps it in the URL. The server stores it and does not read it."`
	CreatedAt time.Time      `json:"created_at"`
}

// SavedViewList is the list of saved views, sorted by name.
type SavedViewList struct {
	Views []SavedView `json:"views"`
}

// SavedViewRequest makes or changes a saved view.
type SavedViewRequest struct {
	Name  string         `json:"name" minLength:"1" maxLength:"100"`
	Query map[string]any `json:"query"`
}

type viewPath struct {
	ID string `path:"id" doc:"The saved view ID."`
}

type createViewInput struct{ Body SavedViewRequest }
type updateViewInput struct {
	ID   string `path:"id" doc:"The saved view ID."`
	Body SavedViewRequest
}
type viewListOutput struct{ Body SavedViewList }
type viewOutput struct{ Body SavedView }

func registerViews(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/views", "list-views", "Saved views",
		"List saved views",
		"All saved Explore views.", nil),
		s.listViews)
	huma.Register(api, created(operation(http.MethodPost, "/views", "create-view", "Saved views",
		"Save a view",
		"Saves an Explore query with a name.", []int{http.StatusConflict, http.StatusUnprocessableEntity})),
		s.createView)
	huma.Register(api, operation(http.MethodPut, "/views/{id}", "update-view", "Saved views",
		"Change a saved view",
		"Replaces the name and the query of a saved view.", []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.updateView)
	huma.Register(api, operation(http.MethodDelete, "/views/{id}", "delete-view", "Saved views",
		"Delete a saved view",
		"Deletes a saved view.", []int{http.StatusNotFound}),
		s.deleteView)
}

func viewOf(v storage.SavedView) (SavedView, error) {
	out := SavedView{ID: v.ID, Name: v.Name, CreatedAt: v.CreatedAt}
	if err := json.Unmarshal(v.Query, &out.Query); err != nil {
		return SavedView{}, fmt.Errorf("read saved view %s: %w", v.ID, err)
	}
	if out.Query == nil {
		out.Query = map[string]any{}
	}
	return out, nil
}

// viewRequest checks a request and returns its name and its query as JSON.
func viewRequest(r SavedViewRequest) (string, json.RawMessage, error) {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return "", nil, NewProblem(http.StatusUnprocessableEntity, "The name is empty.", "Give the view a name.")
	}
	query := r.Query
	if query == nil {
		query = map[string]any{}
	}
	text, err := json.Marshal(query)
	if err != nil {
		return "", nil, NewProblem(http.StatusUnprocessableEntity, "The server cannot store the query: "+err.Error()+".", "Send the query as a JSON object.")
	}
	return name, text, nil
}

func (s *server) listViews(ctx context.Context, _ *struct{}) (*viewListOutput, error) {
	list, err := s.Store.ListViews(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &viewListOutput{Body: SavedViewList{Views: make([]SavedView, len(list))}}
	for i, v := range list {
		if out.Body.Views[i], err = viewOf(v); err != nil {
			return nil, problemOf(err)
		}
	}
	return out, nil
}

func (s *server) createView(ctx context.Context, in *createViewInput) (*viewOutput, error) {
	name, query, err := viewRequest(in.Body)
	if err != nil {
		return nil, err
	}
	v, err := s.Store.CreateView(ctx, name, query)
	if err != nil {
		return nil, problemOf(err)
	}
	return s.viewOutput(v)
}

func (s *server) updateView(ctx context.Context, in *updateViewInput) (*viewOutput, error) {
	name, query, err := viewRequest(in.Body)
	if err != nil {
		return nil, err
	}
	v, err := s.Store.UpdateView(ctx, in.ID, name, query)
	if err != nil {
		return nil, problemOf(err)
	}
	return s.viewOutput(v)
}

func (s *server) viewOutput(v storage.SavedView) (*viewOutput, error) {
	out, err := viewOf(v)
	if err != nil {
		return nil, problemOf(err)
	}
	return &viewOutput{Body: out}, nil
}

func (s *server) deleteView(ctx context.Context, in *viewPath) (*struct{}, error) {
	if err := s.Store.DeleteView(ctx, in.ID); err != nil {
		return nil, problemOf(err)
	}
	return &struct{}{}, nil
}
