package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestSettingsPageGain(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		want     string
	}{
		{name: "no audio", contents: defaultSettingsJSON, want: ""},
		{name: "audio without gain", contents: fullSettingsJSON, want: ""},
		{name: "gain set", contents: strings.Replace(fullSettingsJSON, `"offset":"110ms"`, `"offset":"110ms","gain":75`, 1), want: "75"},
		{name: "gain zero", contents: strings.Replace(fullSettingsJSON, `"offset":"110ms"`, `"offset":"110ms","gain":0`, 1), want: "0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, _ := settingsHandler(t, tt.contents)

			body := send(t, handler, http.MethodGet, "/settings", login(t, handler), nil).Body.String()

			input := formTag(t, body, "<input", "audio_gain")
			if !strings.Contains(input, `type="number"`) {
				t.Errorf("audio_gain input = %q, want type=\"number\"", input)
			}
			if !strings.Contains(input, `value="`+tt.want+`"`) {
				t.Errorf("audio_gain input = %q, want value %q", input, tt.want)
			}
		})
	}
}

func TestSettingsSaveGain(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int
		wantNil bool
	}{
		{name: "empty leaves the mic alone", value: "", wantNil: true},
		{name: "zero", value: "0", want: 0},
		{name: "middle", value: "75", want: 75},
		{name: "highest", value: "100", want: 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, path := settingsHandler(t, defaultSettingsJSON)
			form := fullSettingsForm()
			form.Set("audio_gain", tt.value)

			recorder := postSettings(t, handler, login(t, handler), form)

			if recorder.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
			}
			saved := parseSaved(t, path)
			if saved.AudioConfig == nil {
				t.Fatal("AudioConfig = nil, want set")
			}
			if tt.wantNil {
				if saved.AudioConfig.Gain != nil {
					t.Errorf("Gain = %d, want nil", *saved.AudioConfig.Gain)
				}
				return
			}
			if saved.AudioConfig.Gain == nil {
				t.Fatalf("Gain = nil, want %d", tt.want)
			}
			if *saved.AudioConfig.Gain != tt.want {
				t.Errorf("Gain = %d, want %d", *saved.AudioConfig.Gain, tt.want)
			}
		})
	}
}

func TestSettingsInvalidGain(t *testing.T) {
	for _, value := range []string{"loud", "-1", "101", "7.5"} {
		t.Run(value, func(t *testing.T) {
			handler, path := settingsHandler(t, defaultSettingsJSON)
			before := readFile(t, path)
			form := fullSettingsForm()
			form.Set("audio_gain", value)

			recorder := postSettings(t, handler, login(t, handler), form)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if after := readFile(t, path); after != before {
				t.Errorf("config file changed:\n%s", after)
			}
			body := recorder.Body.String()
			if _, found := tagWith(body, "<p", "text-danger"); !found {
				t.Errorf("page shows no text-danger error:\n%s", body)
			}
			if input := formTag(t, body, "<input", "audio_gain"); !strings.Contains(input, `value="`+value+`"`) {
				t.Errorf("audio_gain input = %q, want the typed value %q kept", input, value)
			}
		})
	}
}

func TestSettingsGainIgnoredWithoutAudio(t *testing.T) {
	handler, path := settingsHandler(t, defaultSettingsJSON)
	form := fullSettingsForm()
	form.Del("audio_enabled")
	form.Set("audio_gain", "loud")

	recorder := postSettings(t, handler, login(t, handler), form)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if saved := parseSaved(t, path); saved.AudioConfig != nil {
		t.Errorf("AudioConfig = %+v, want nil", saved.AudioConfig)
	}
}
