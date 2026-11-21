package api

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// MappingProfile is a saved mapping.
type MappingProfile struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Version int            `json:"version" minimum:"1" doc:"Increases by one at each change."`
	BuiltIn bool           `json:"built_in" doc:"You cannot change or delete a built-in profile."`
	Plugin  string         `json:"plugin,omitempty" doc:"The name of the mapping plugin of the profile. You cannot change or delete it. Absent for a built-in or saved profile."`
	Mapping domain.Mapping `json:"mapping"`
}

// MappingProfileList is the list of mapping profiles, built-in profiles first.
type MappingProfileList struct {
	Profiles []MappingProfile `json:"profiles"`
}

// MappingProfileRequest makes or changes a mapping profile.
type MappingProfileRequest struct {
	Name    string         `json:"name" minLength:"1" maxLength:"100"`
	Mapping domain.Mapping `json:"mapping"`
}

// MappingProfileImportRequest has an exported mapping profile.
type MappingProfileImportRequest struct {
	Definition string `json:"definition" minLength:"1" doc:"The YAML text of an exported mapping profile."`
}

type mappingPath struct {
	ID string `path:"id" doc:"The mapping profile ID."`
}

type createMappingInput struct{ Body MappingProfileRequest }
type updateMappingInput struct {
	ID   string `path:"id" doc:"The mapping profile ID."`
	Body MappingProfileRequest
}
type importMappingInput struct{ Body MappingProfileImportRequest }
type mappingListOutput struct{ Body MappingProfileList }
type mappingOutput struct{ Body MappingProfile }

func registerMappings(api huma.API, s *server) {
	writeErrs := []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}

	huma.Register(api, operation(http.MethodGet, "/mappings", "list-mappings", "Mapping profiles",
		"List mapping profiles",
		"All built-in and saved mapping profiles.", nil),
		s.listMappings)
	huma.Register(api, created(operation(http.MethodPost, "/mappings", "create-mapping", "Mapping profiles",
		"Save a mapping profile",
		"Saves a new mapping profile.", []int{http.StatusConflict, http.StatusUnprocessableEntity})),
		s.createMapping)
	huma.Register(api, operation(http.MethodPut, "/mappings/{id}", "update-mapping", "Mapping profiles",
		"Change a mapping profile",
		"Replaces the name and the mapping of a saved profile. You cannot change a built-in profile. A profile of a plugin gives 409 with the type profile-from-plugin.", writeErrs),
		s.updateMapping)
	huma.Register(api, operation(http.MethodDelete, "/mappings/{id}", "delete-mapping", "Mapping profiles",
		"Delete a mapping profile",
		"Deletes a saved profile. Imports that used it keep their mapping. You cannot delete a built-in profile. A profile of a plugin gives 409 with the type profile-from-plugin.", []int{http.StatusNotFound, http.StatusConflict}),
		s.deleteMapping)
	huma.Register(api, download(operation(http.MethodGet, "/mappings/{id}/export", "export-mapping", "Mapping profiles",
		"Export a mapping profile",
		"The mapping profile as a YAML file.", []int{http.StatusNotFound}), "application/yaml"),
		s.exportMapping)
	huma.Register(api, created(operation(http.MethodPost, "/mappings/import", "import-mapping", "Mapping profiles",
		"Import a mapping profile",
		"Saves a mapping profile from an exported YAML file.", []int{http.StatusConflict, http.StatusUnprocessableEntity})),
		s.importMapping)
}

func profileOf(p storage.MappingProfile) MappingProfile {
	return MappingProfile{ID: p.ID, Name: p.Name, Version: p.Version, BuiltIn: p.BuiltIn, Plugin: p.Plugin, Mapping: p.Mapping}
}

func invalidMapping(err error) error {
	return NewProblem(http.StatusUnprocessableEntity, err.Error(), "Correct the mapping and send it again.")
}

// profileOfRequest checks a request and returns the profile that it describes.
func profileOfRequest(r MappingProfileRequest) (mappings.Profile, error) {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return mappings.Profile{}, NewProblem(http.StatusUnprocessableEntity, "The name is empty.", "Give the profile a name.")
	}
	if err := r.Mapping.Validate(); err != nil {
		return mappings.Profile{}, invalidMapping(err)
	}
	return mappings.Profile{Name: name, Mapping: r.Mapping}, nil
}

func (s *server) listMappings(ctx context.Context, _ *struct{}) (*mappingListOutput, error) {
	// The scan writes the profiles of the mapping plugins, so that a plugin that the user installed with no server shows now.
	if s.Plugins != nil {
		if _, _, err := s.Plugins.List(ctx, s.Store); err != nil {
			return nil, problemOf(err)
		}
	}
	list, err := s.Store.ListProfiles(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &mappingListOutput{Body: MappingProfileList{Profiles: make([]MappingProfile, len(list))}}
	for i, p := range list {
		out.Body.Profiles[i] = profileOf(p)
	}
	return out, nil
}

func (s *server) createMapping(ctx context.Context, in *createMappingInput) (*mappingOutput, error) {
	req, err := profileOfRequest(in.Body)
	if err != nil {
		return nil, err
	}
	p, err := s.Store.CreateProfile(ctx, req)
	if err != nil {
		return nil, problemOf(err)
	}
	return &mappingOutput{Body: profileOf(p)}, nil
}

func (s *server) updateMapping(ctx context.Context, in *updateMappingInput) (*mappingOutput, error) {
	req, err := profileOfRequest(in.Body)
	if err != nil {
		return nil, err
	}
	p, err := s.Store.UpdateProfile(ctx, in.ID, req)
	if err != nil {
		return nil, problemOf(err)
	}
	return &mappingOutput{Body: profileOf(p)}, nil
}

func (s *server) deleteMapping(ctx context.Context, in *mappingPath) (*struct{}, error) {
	if err := s.Store.DeleteProfile(ctx, in.ID); err != nil {
		return nil, problemOf(err)
	}
	return &struct{}{}, nil
}

func (s *server) exportMapping(ctx context.Context, in *mappingPath) (*huma.StreamResponse, error) {
	p, err := s.Store.GetProfile(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "application/yaml")
		hctx.SetHeader("Content-Disposition", attachment(p.Name+".yaml"))
		_, _ = io.WriteString(hctx.BodyWriter(), p.Definition)
	}}, nil
}

func (s *server) importMapping(ctx context.Context, in *importMappingInput) (*mappingOutput, error) {
	parsed, err := mappings.Parse([]byte(in.Body.Definition))
	if err != nil {
		return nil, invalidMapping(err)
	}
	p, err := s.Store.CreateProfile(ctx, parsed)
	if err != nil {
		return nil, problemOf(err)
	}
	return &mappingOutput{Body: profileOf(p)}, nil
}
