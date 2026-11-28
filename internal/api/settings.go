package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/text/language"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Theme is the color scheme of the UI.
type Theme string

const (
	ThemeSystem Theme = "system"
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
)

func (Theme) Values() []Theme { return []Theme{ThemeSystem, ThemeLight, ThemeDark} }

// Settings are the workspace settings. PUT replaces all of them.
type Settings struct {
	SettleWindowDays   int    `json:"settle_window_days" minimum:"0" maximum:"14" doc:"The last days before the data end date that can still change. The default is 2."`
	ReportingTimeZone  string `json:"reporting_time_zone" minLength:"1" doc:"The IANA time zone that the UI shows instants in. The default is the time zone of the computer."`
	UploadLimitBytes   int64  `json:"upload_limit_bytes" minimum:"1048576" doc:"The largest file that the browser can upload. The default is 2 GB (2147483648)."`
	NumberFormat       string `json:"number_format" minLength:"1" doc:"\"system\" for the browser locale, or a BCP 47 locale such as \"en-US\" or \"de-DE\". The default is system."`
	Theme              Theme  `json:"theme" doc:"The default is system."`
	LookbackWindowDays int    `json:"lookback_window_days" minimum:"7" maximum:"365" doc:"The days that event rules examine, up to the reference date. The default is 90."`
}

// SettingsUpdate is the answer to a change of settings.
type SettingsUpdate struct {
	Settings
	Job *Job `json:"job,omitempty" doc:"The analysis run job that a new settle window or lookback window started. Absent when these did not change or the workspace has no data."`
}

type settingsInput struct{ Body Settings }
type settingsOutput struct{ Body Settings }
type settingsUpdateOutput struct{ Body SettingsUpdate }

func registerSettings(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/settings", "get-settings", "Settings",
		"Get settings",
		"The workspace settings.", nil),
		s.getSettings)
	huma.Register(api, operation(http.MethodPut, "/settings", "update-settings", "Settings",
		"Change settings",
		"Replaces all workspace settings. A new settle window or lookback window starts an analysis run.", []int{http.StatusUnprocessableEntity}),
		s.updateSettings)
}

// Setting keys in the setting table.
const (
	settingReportingTimeZone = "reporting_time_zone"
	settingUploadLimit       = "upload_limit_bytes"
	settingNumberFormat      = "number_format"
	settingTheme             = "theme"
)

// defaultUploadLimit is 2 GB (section 5.1.1).
const defaultUploadLimit = 2 << 30

var localePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)

// settings returns the stored settings, with the default for each missing value.
func (s *server) settings(ctx context.Context) (Settings, error) {
	stored, err := s.Store.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	out := Settings{
		SettleWindowDays: analytics.DefaultSettleWindowDays, ReportingTimeZone: localTimeZone(),
		UploadLimitBytes: defaultUploadLimit, NumberFormat: "system", Theme: ThemeSystem,
		LookbackWindowDays: domain.DefaultLookbackDays,
	}
	for key, dst := range map[string]any{
		analytics.SettleWindowSetting: &out.SettleWindowDays, settingReportingTimeZone: &out.ReportingTimeZone,
		settingUploadLimit: &out.UploadLimitBytes, settingNumberFormat: &out.NumberFormat, settingTheme: &out.Theme,
		domain.LookbackSetting: &out.LookbackWindowDays,
	} {
		if raw, ok := stored[key]; ok {
			if err := json.Unmarshal(raw, dst); err != nil {
				return Settings{}, fmt.Errorf("read setting %s: %w", key, err)
			}
		}
	}
	return out, nil
}

func (s *server) getSettings(ctx context.Context, _ *struct{}) (*settingsOutput, error) {
	out, err := s.settings(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &settingsOutput{Body: out}, nil
}

func (s *server) updateSettings(ctx context.Context, in *settingsInput) (*settingsUpdateOutput, error) {
	v := in.Body
	if domain.ValidateTimeZone(v.ReportingTimeZone) != nil {
		return nil, NewProblem(http.StatusUnprocessableEntity, "reporting_time_zone is not a time zone.",
			"Use an IANA name, for example \"UTC\" or \"America/Los_Angeles\".")
	}
	if !validNumberFormat(v.NumberFormat) {
		return nil, NewProblem(http.StatusUnprocessableEntity, "number_format is not a known locale.",
			"Use \"system\" or a BCP 47 locale such as \"en-US\" or \"de-DE\".")
	}
	old, err := s.settings(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	err = s.Store.PutSettings(ctx, map[string]any{
		analytics.SettleWindowSetting: v.SettleWindowDays, settingReportingTimeZone: v.ReportingTimeZone,
		settingUploadLimit: v.UploadLimitBytes, settingNumberFormat: v.NumberFormat, settingTheme: v.Theme,
		domain.LookbackSetting: v.LookbackWindowDays,
	})
	if err != nil {
		return nil, problemOf(err)
	}
	stored, err := s.settings(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &settingsUpdateOutput{Body: SettingsUpdate{Settings: stored}}
	if stored.SettleWindowDays == old.SettleWindowDays && stored.LookbackWindowDays == old.LookbackWindowDays {
		return out, nil
	}
	j, err := s.analyzeIfData(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	if j != nil {
		job := jobOf(*j)
		out.Body.Job = &job
	}
	return out, nil
}

// validNumberFormat accepts "system" or a locale whose language is known, so "xx" is not valid.
func validNumberFormat(format string) bool {
	if format == "system" {
		return true
	}
	_, err := language.Parse(format)
	return localePattern.MatchString(format) && err == nil
}

// localTimeZone returns the IANA name of the time zone of the computer, or UTC if it is not known.
func localTimeZone() string {
	if tz := os.Getenv("TZ"); domain.ValidateTimeZone(tz) == nil {
		return tz
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(link, "zoneinfo/"); ok && domain.ValidateTimeZone(name) == nil {
			return name
		}
	}
	if name := time.Local.String(); domain.ValidateTimeZone(name) == nil {
		return name
	}
	return "UTC"
}
