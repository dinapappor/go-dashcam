package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dinapappor/go-dashcam/config"
)

const defaultSettingsJSON = `{"dashcam_title":"Old Title","output_directory":"videos","speed_unit":"km/h","video_config":{"video_source":"/dev/video0","width":1280,"height":720,"fps":30,"segmented":true,"segment_duration":"1m"},"web_config":{"listen":":8080","password":"hunter2"}}`

const continuousSettingsJSON = `{"dashcam_title":"Mph Cam","output_directory":"videos","speed_unit":"mph","video_config":{"video_source":"/dev/video0","width":1280,"height":720,"fps":30,"segmented":false},"web_config":{"listen":":8080","password":"hunter2"}}`

func writeSettingsConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dashcam_config.json")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func settingsHandler(t *testing.T, contents string) (http.Handler, string) {
	t.Helper()
	path := writeSettingsConfig(t, contents)
	return newHandler(testConfig(t.TempDir()), path), path
}

func postSettings(t *testing.T, handler http.Handler, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func parseSaved(t *testing.T, path string) config.Config {
	t.Helper()
	cfg, err := config.ParseConfig(path)
	if err != nil {
		t.Fatalf("saved config does not parse: %v\n%s", err, readFile(t, path))
	}
	return cfg
}

func formTag(t *testing.T, body, element, name string) string {
	t.Helper()
	tag, found := tagWith(body, element, `name="`+name+`"`)
	if !found {
		t.Fatalf("page has no %s with name %q:\n%s", element, name, body)
	}
	return tag
}

func optionSelected(t *testing.T, body, value string) bool {
	t.Helper()
	tag, found := tagWith(body, "<option", `value="`+value+`"`)
	if !found {
		t.Fatalf("page has no <option> with value %q:\n%s", value, body)
	}
	return strings.Contains(tag, "selected")
}

func validSettingsForm() url.Values {
	return url.Values{
		"dashcam_title":    {"New Title"},
		"speed_unit":       {"mph"},
		"segmented":        {"on"},
		"segment_duration": {"2m"},
	}
}

func TestSettingsPage(t *testing.T) {
	tests := []struct {
		name         string
		contents     string
		wantTitle    string
		wantSelected string
		wantOther    string
		wantChecked  bool
		wantDuration string
	}{
		{"segmented km/h", defaultSettingsJSON, "Old Title", "km/h", "mph", true, "1m"},
		{"continuous mph", continuousSettingsJSON, "Mph Cam", "mph", "km/h", false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, _ := settingsHandler(t, tt.contents)

			recorder := send(t, handler, http.MethodGet, "/settings", login(t, handler), nil)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusOK, recorder.Body.String())
			}
			if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
				t.Errorf("Content-Type = %q, want text/html", contentType)
			}
			body := recorder.Body.String()

			form, found := tagWith(body, "<form", `action="/settings"`)
			if !found {
				t.Fatalf("page has no <form action=\"/settings\">:\n%s", body)
			}
			if !strings.Contains(form, `method="post"`) {
				t.Errorf("settings form = %q, want method=\"post\"", form)
			}

			title := formTag(t, body, "<input", "dashcam_title")
			if !strings.Contains(title, `value="`+tt.wantTitle+`"`) {
				t.Errorf("dashcam_title input = %q, want value %q", title, tt.wantTitle)
			}

			formTag(t, body, "<select", "speed_unit")
			if !optionSelected(t, body, tt.wantSelected) {
				t.Errorf("option %q is not selected", tt.wantSelected)
			}
			if optionSelected(t, body, tt.wantOther) {
				t.Errorf("option %q is selected, want only %q", tt.wantOther, tt.wantSelected)
			}

			segmented := formTag(t, body, "<input", "segmented")
			if !strings.Contains(segmented, `type="checkbox"`) {
				t.Errorf("segmented input = %q, want type=\"checkbox\"", segmented)
			}
			if got := strings.Contains(segmented, "checked"); got != tt.wantChecked {
				t.Errorf("segmented checked = %v, want %v (%q)", got, tt.wantChecked, segmented)
			}

			duration := formTag(t, body, "<input", "segment_duration")
			if !strings.Contains(duration, `value="`+tt.wantDuration+`"`) {
				t.Errorf("segment_duration input = %q, want value %q", duration, tt.wantDuration)
			}

			if strings.Contains(body, testPassword) {
				t.Errorf("settings page leaks the password:\n%s", body)
			}
			if strings.Contains(body, "Saved") {
				t.Errorf("page says Saved without ?saved=1:\n%s", body)
			}
		})
	}
}

func TestSettingsPageSavedMessage(t *testing.T) {
	handler, _ := settingsHandler(t, defaultSettingsJSON)

	recorder := send(t, handler, http.MethodGet, "/settings?saved=1", login(t, handler), nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if !strings.Contains(recorder.Body.String(), "Saved") {
		t.Errorf("page does not say Saved:\n%s", recorder.Body.String())
	}
}

func TestSettingsPageEscapesTitle(t *testing.T) {
	handler, _ := settingsHandler(t, strings.Replace(defaultSettingsJSON, "Old Title", `Bob's \"cam\" <b>`, 1))

	recorder := send(t, handler, http.MethodGet, "/settings", login(t, handler), nil)

	if strings.Contains(recorder.Body.String(), "<b>") {
		t.Errorf("title is not escaped:\n%s", recorder.Body.String())
	}
}

func TestSettingsSave(t *testing.T) {
	handler, path := settingsHandler(t, defaultSettingsJSON)
	before := parseSaved(t, path)

	recorder := postSettings(t, handler, login(t, handler), validSettingsForm())

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if location := recorder.Header().Get("Location"); location != "/settings?saved=1" {
		t.Errorf("Location = %q, want %q", location, "/settings?saved=1")
	}

	after := parseSaved(t, path)
	if after.DashcamTitle != "New Title" {
		t.Errorf("DashcamTitle = %q, want %q", after.DashcamTitle, "New Title")
	}
	if after.SpeedUnit != "mph" {
		t.Errorf("SpeedUnit = %q, want %q", after.SpeedUnit, "mph")
	}
	if !after.VideoConfig.Segmented {
		t.Errorf("Segmented = false, want true")
	}
	if after.VideoConfig.SegmentDuration != "2m" {
		t.Errorf("SegmentDuration = %q, want %q", after.VideoConfig.SegmentDuration, "2m")
	}

	if after.WebConfig == nil || after.WebConfig.Password != before.WebConfig.Password {
		t.Errorf("password changed: %+v", after.WebConfig)
	}
	if after.VideoConfig.VideoSource != before.VideoConfig.VideoSource ||
		after.VideoConfig.Width != before.VideoConfig.Width ||
		after.VideoConfig.Height != before.VideoConfig.Height ||
		after.VideoConfig.FrameRate != before.VideoConfig.FrameRate {
		t.Errorf("video settings changed: before %+v, after %+v", before.VideoConfig, after.VideoConfig)
	}
	if after.OutputDirectory != before.OutputDirectory {
		t.Errorf("OutputDirectory = %q, want %q", after.OutputDirectory, before.OutputDirectory)
	}
}

func TestSettingsSaveUnchecked(t *testing.T) {
	handler, path := settingsHandler(t, defaultSettingsJSON)
	form := validSettingsForm()
	form.Del("segmented")
	form.Set("segment_duration", "")

	recorder := postSettings(t, handler, login(t, handler), form)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if parseSaved(t, path).VideoConfig.Segmented {
		t.Errorf("Segmented = true, want false when the box is unchecked")
	}
}

func TestSettingsSaveThenShow(t *testing.T) {
	handler, _ := settingsHandler(t, defaultSettingsJSON)
	cookie := login(t, handler)

	postSettings(t, handler, cookie, validSettingsForm())
	recorder := send(t, handler, http.MethodGet, "/settings", cookie, nil)

	body := recorder.Body.String()
	if title := formTag(t, body, "<input", "dashcam_title"); !strings.Contains(title, `value="New Title"`) {
		t.Errorf("dashcam_title input = %q, want the saved value", title)
	}
	if !optionSelected(t, body, "mph") {
		t.Errorf("mph is not selected after saving it")
	}
}

func TestSettingsInvalid(t *testing.T) {
	tests := []struct {
		name  string
		field string
		value string
	}{
		{"bad duration", "segment_duration", "soon"},
		{"zero duration", "segment_duration", "0s"},
		{"negative duration", "segment_duration", "-1m"},
		{"empty duration", "segment_duration", ""},
		{"bad speed unit", "speed_unit", "knots"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, path := settingsHandler(t, defaultSettingsJSON)
			before := readFile(t, path)
			form := validSettingsForm()
			form.Set(tt.field, tt.value)

			recorder := postSettings(t, handler, login(t, handler), form)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if after := readFile(t, path); after != before {
				t.Errorf("config file changed:\n%s", after)
			}
			entries, err := os.ReadDir(filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Errorf("config dir has %d entries, want 1 (temp file left?)", len(entries))
			}

			body := recorder.Body.String()
			if _, found := tagWith(body, "<p", "text-danger"); !found {
				t.Errorf("page shows no text-danger error:\n%s", body)
			}
			if title := formTag(t, body, "<input", "dashcam_title"); !strings.Contains(title, `value="New Title"`) {
				t.Errorf("dashcam_title input = %q, want the typed value kept", title)
			}
			if tt.field == "segment_duration" {
				duration := formTag(t, body, "<input", "segment_duration")
				if !strings.Contains(duration, `value="`+tt.value+`"`) {
					t.Errorf("segment_duration input = %q, want the typed value %q kept", duration, tt.value)
				}
			}
			if strings.Contains(body, testPassword) {
				t.Errorf("error page leaks the password:\n%s", body)
			}
		})
	}
}

func TestSettingsMissingConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	handler := newHandler(testConfig(t.TempDir()), path)
	cookie := login(t, handler)

	if recorder := send(t, handler, http.MethodGet, "/settings", cookie, nil); recorder.Code != http.StatusInternalServerError {
		t.Errorf("GET status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if recorder := postSettings(t, handler, cookie, validSettingsForm()); recorder.Code != http.StatusInternalServerError {
		t.Errorf("POST status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if _, err := os.Stat(path); err == nil {
		t.Errorf("POST created the missing config file")
	}
}

func TestSettingsPostWithoutLoginKeepsFile(t *testing.T) {
	handler, path := settingsHandler(t, defaultSettingsJSON)
	before := readFile(t, path)

	recorder := postSettings(t, handler, nil, validSettingsForm())

	if recorder.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if after := readFile(t, path); after != before {
		t.Errorf("config file changed without login:\n%s", after)
	}
}

func TestSettingsWrongMethod(t *testing.T) {
	handler, _ := settingsHandler(t, defaultSettingsJSON)

	recorder := send(t, handler, http.MethodDelete, "/settings", login(t, handler), nil)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
}
