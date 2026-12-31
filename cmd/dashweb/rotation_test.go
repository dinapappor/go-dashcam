package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestSettingsPageRotation(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		want     string
		other    string
	}{
		{"missing shows 0", defaultSettingsJSON, "0", "180"},
		{"180", strings.Replace(defaultSettingsJSON, `"fps":30`, `"fps":30,"rotation":180`, 1), "180", "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, _ := settingsHandler(t, tt.contents)
			body := send(t, handler, http.MethodGet, "/settings", login(t, handler), nil).Body.String()

			formTag(t, body, "<select", "rotation")
			if !optionSelected(t, body, tt.want) {
				t.Errorf("option %q is not selected", tt.want)
			}
			if optionSelected(t, body, tt.other) {
				t.Errorf("option %q is selected", tt.other)
			}
		})
	}
}

func TestSettingsSaveRotation(t *testing.T) {
	handler, path := settingsHandler(t, defaultSettingsJSON)
	cookie := login(t, handler)
	for _, tt := range []struct {
		value string
		want  int
	}{
		{"180", 180},
		{"0", 0},
	} {
		form := validSettingsForm()
		form.Set("rotation", tt.value)

		recorder := postSettings(t, handler, cookie, form)
		if recorder.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
		}
		if got := parseSaved(t, path).VideoConfig.Rotation; got != tt.want {
			t.Errorf("Rotation = %d, want %d", got, tt.want)
		}
		body := send(t, handler, http.MethodGet, "/settings", cookie, nil).Body.String()
		if !optionSelected(t, body, tt.value) {
			t.Errorf("option %q is not selected after saving it", tt.value)
		}
	}
}

func TestSettingsInvalidRotation(t *testing.T) {
	for _, value := range []string{"90", "-180", "sideways"} {
		t.Run(value, func(t *testing.T) {
			handler, path := settingsHandler(t, defaultSettingsJSON)
			before := readFile(t, path)
			form := validSettingsForm()
			form.Set("rotation", value)

			recorder := postSettings(t, handler, login(t, handler), form)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if after := readFile(t, path); after != before {
				t.Errorf("config file changed:\n%s", after)
			}
			if _, found := tagWith(recorder.Body.String(), "<p", "text-danger"); !found {
				t.Error("page shows no text-danger error")
			}
		})
	}
}
