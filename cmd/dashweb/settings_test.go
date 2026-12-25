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
	return newHandler(testConfig(t.TempDir()), path, noRestart), path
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
		"output_directory": {"videos"},
		"video_source":     {"/dev/video0"},
		"width":            {"1280"},
		"height":           {"720"},
		"fps":              {"30"},
		"pixel_format":     {"MJPG"},
		"encoder":          {"software"},
		"encoder_device":   {""},
		"bitrate":          {""},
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
	handler := newHandler(testConfig(t.TempDir()), path, noRestart)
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

const fullSettingsJSON = `{"dashcam_title":"Full Cam","output_directory":"/var/lib/dashcam/videos","speed_unit":"km/h","video_config":{"video_source":"/dev/video2","width":1920,"height":1080,"fps":30,"segmented":true,"segment_duration":"1m","pixel_format":"YU12","encoder":"v4l2m2m","encoder_device":"/dev/video11","bitrate":8000000},"audio_config":{"device":"plughw:Device","offset":"110ms"},"gps_config":{"type":"serial","device":"/dev/ttyACM0","protocol":"ubx","aiding":false},"web_config":{"listen":":8080","password":"hunter2"}}`

const i2cSettingsJSON = `{"dashcam_title":"I2C Cam","output_directory":"videos","speed_unit":"km/h","video_config":{"video_source":"/dev/video0","width":1280,"height":720,"fps":30,"segmented":false},"gps_config":{"type":"i2c","device":"/dev/i2c-1","address":"0x10","protocol":"pmtk"},"web_config":{"listen":":8080","password":"hunter2"}}`

func fullSettingsForm() url.Values {
	return url.Values{
		"dashcam_title":    {"Full Cam"},
		"speed_unit":       {"km/h"},
		"output_directory": {"/var/lib/dashcam/videos"},
		"video_source":     {"/dev/video2"},
		"width":            {"1920"},
		"height":           {"1080"},
		"fps":              {"25"},
		"pixel_format":     {"YU12"},
		"encoder":          {"v4l2m2m"},
		"encoder_device":   {"/dev/video11"},
		"bitrate":          {"8000000"},
		"segmented":        {"on"},
		"segment_duration": {"1m"},
		"audio_enabled":    {"on"},
		"audio_device":     {"plughw:Device"},
		"audio_offset":     {"110ms"},
		"gps_enabled":      {"on"},
		"gps_type":         {"serial"},
		"gps_protocol":     {"ubx"},
		"gps_device":       {"/dev/ttyACM0"},
		"gps_address":      {""},
	}
}

func TestSettingsPageAllFields(t *testing.T) {
	tests := []struct {
		name        string
		contents    string
		inputs      map[string]string
		selected    []string
		notSelected []string
		checked     map[string]bool
	}{
		{
			name:     "no audio or gps",
			contents: defaultSettingsJSON,
			inputs: map[string]string{
				"output_directory": "videos",
				"video_source":     "/dev/video0",
				"width":            "1280",
				"height":           "720",
				"fps":              "30",
				"encoder_device":   "",
				"bitrate":          "",
				"audio_device":     "",
				"audio_offset":     "",
				"gps_device":       "",
				"gps_address":      "",
			},
			selected:    []string{"MJPG", "software"},
			notSelected: []string{"YU12", "v4l2m2m"},
			checked:     map[string]bool{"audio_enabled": false, "gps_enabled": false, "gps_aiding": true},
		},
		{
			name:     "hardware, audio and serial gps",
			contents: fullSettingsJSON,
			inputs: map[string]string{
				"output_directory": "/var/lib/dashcam/videos",
				"video_source":     "/dev/video2",
				"width":            "1920",
				"height":           "1080",
				"fps":              "30",
				"encoder_device":   "/dev/video11",
				"bitrate":          "8000000",
				"audio_device":     "plughw:Device",
				"audio_offset":     "110ms",
				"gps_device":       "/dev/ttyACM0",
				"gps_address":      "",
			},
			selected:    []string{"YU12", "v4l2m2m", "serial", "ubx"},
			notSelected: []string{"MJPG", "software", "i2c", "pmtk"},
			checked:     map[string]bool{"audio_enabled": true, "gps_enabled": true, "gps_aiding": false},
		},
		{
			name:     "i2c gps",
			contents: i2cSettingsJSON,
			inputs: map[string]string{
				"gps_device":  "/dev/i2c-1",
				"gps_address": "0x10",
			},
			selected:    []string{"i2c", "pmtk"},
			notSelected: []string{"serial", "ubx"},
			checked:     map[string]bool{"audio_enabled": false, "gps_enabled": true, "gps_aiding": true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, _ := settingsHandler(t, tt.contents)

			recorder := send(t, handler, http.MethodGet, "/settings", login(t, handler), nil)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusOK, recorder.Body.String())
			}
			body := recorder.Body.String()

			for name, want := range tt.inputs {
				input := formTag(t, body, "<input", name)
				if !strings.Contains(input, `value="`+want+`"`) {
					t.Errorf("%s input = %q, want value %q", name, input, want)
				}
			}
			for _, name := range []string{"pixel_format", "encoder", "gps_type", "gps_protocol"} {
				formTag(t, body, "<select", name)
			}
			for _, value := range tt.selected {
				if !optionSelected(t, body, value) {
					t.Errorf("option %q is not selected", value)
				}
			}
			for _, value := range tt.notSelected {
				if optionSelected(t, body, value) {
					t.Errorf("option %q is selected", value)
				}
			}
			for name, want := range tt.checked {
				box := formTag(t, body, "<input", name)
				if !strings.Contains(box, `type="checkbox"`) {
					t.Errorf("%s input = %q, want type=\"checkbox\"", name, box)
				}
				if got := strings.Contains(box, "checked"); got != want {
					t.Errorf("%s checked = %v, want %v (%q)", name, got, want, box)
				}
			}
			if strings.Contains(body, testPassword) {
				t.Errorf("settings page leaks the password:\n%s", body)
			}
		})
	}
}

func TestSettingsSaveAllFields(t *testing.T) {
	tests := []struct {
		name   string
		change func(url.Values)
		check  func(*testing.T, config.Config)
	}{
		{
			name:   "everything",
			change: func(url.Values) {},
			check: func(t *testing.T, cfg config.Config) {
				if cfg.DashcamTitle != "Full Cam" || cfg.SpeedUnit != "km/h" || cfg.OutputDirectory != "/var/lib/dashcam/videos" {
					t.Errorf("general = %q %q %q, want Full Cam, km/h, /var/lib/dashcam/videos", cfg.DashcamTitle, cfg.SpeedUnit, cfg.OutputDirectory)
				}
				want := config.VideoConfig{
					VideoSource:     "/dev/video2",
					Width:           1920,
					Height:          1080,
					FrameRate:       25,
					Segmented:       true,
					SegmentDuration: "1m",
					PixelFormat:     "YU12",
					Encoder:         "v4l2m2m",
					EncoderDevice:   "/dev/video11",
					Bitrate:         8000000,
				}
				if cfg.VideoConfig != want {
					t.Errorf("VideoConfig = %+v, want %+v", cfg.VideoConfig, want)
				}
				if cfg.AudioConfig == nil {
					t.Fatalf("AudioConfig = nil, want set")
				}
				if cfg.AudioConfig.Device != "plughw:Device" || cfg.AudioConfig.Offset != "110ms" {
					t.Errorf("AudioConfig = %+v, want plughw:Device, 110ms", cfg.AudioConfig)
				}
				if cfg.GPSConfig == nil {
					t.Fatalf("GPSConfig = nil, want set")
				}
				if cfg.GPSConfig.Type != "serial" || cfg.GPSConfig.Device != "/dev/ttyACM0" || cfg.GPSConfig.Protocol != "ubx" {
					t.Errorf("GPSConfig = %+v, want serial, /dev/ttyACM0, ubx", cfg.GPSConfig)
				}
				if cfg.GPSConfig.Aiding == nil || *cfg.GPSConfig.Aiding {
					t.Errorf("Aiding = %v, want explicit false when the box is unchecked", cfg.GPSConfig.Aiding)
				}
			},
		},
		{
			name:   "aiding on",
			change: func(form url.Values) { form.Set("gps_aiding", "on") },
			check: func(t *testing.T, cfg config.Config) {
				if cfg.GPSConfig == nil || cfg.GPSConfig.Aiding == nil || !*cfg.GPSConfig.Aiding {
					t.Errorf("Aiding is not true: %+v", cfg.GPSConfig)
				}
			},
		},
		{
			name: "i2c gps",
			change: func(form url.Values) {
				form.Set("gps_type", "i2c")
				form.Set("gps_device", "/dev/i2c-1")
				form.Set("gps_address", "0x10")
				form.Set("gps_protocol", "pmtk")
			},
			check: func(t *testing.T, cfg config.Config) {
				if cfg.GPSConfig == nil {
					t.Fatalf("GPSConfig = nil, want set")
				}
				if cfg.GPSConfig.Type != "i2c" || cfg.GPSConfig.Device != "/dev/i2c-1" || cfg.GPSConfig.Address != "0x10" || cfg.GPSConfig.Protocol != "pmtk" {
					t.Errorf("GPSConfig = %+v, want i2c, /dev/i2c-1, 0x10, pmtk", cfg.GPSConfig)
				}
			},
		},
		{
			name: "nmea only protocol",
			change: func(form url.Values) {
				form.Set("gps_protocol", "")
			},
			check: func(t *testing.T, cfg config.Config) {
				if cfg.GPSConfig == nil || cfg.GPSConfig.Protocol != "" {
					t.Errorf("GPSConfig = %+v, want empty protocol", cfg.GPSConfig)
				}
			},
		},
		{
			name: "audio off ignores its fields",
			change: func(form url.Values) {
				form.Del("audio_enabled")
				form.Set("audio_device", "")
				form.Set("audio_offset", "soon")
			},
			check: func(t *testing.T, cfg config.Config) {
				if cfg.AudioConfig != nil {
					t.Errorf("AudioConfig = %+v, want nil", cfg.AudioConfig)
				}
			},
		},
		{
			name: "gps off ignores its fields",
			change: func(form url.Values) {
				form.Del("gps_enabled")
				form.Set("gps_type", "usb")
				form.Set("gps_device", "")
			},
			check: func(t *testing.T, cfg config.Config) {
				if cfg.GPSConfig != nil {
					t.Errorf("GPSConfig = %+v, want nil", cfg.GPSConfig)
				}
			},
		},
		{
			name: "empty bitrate with software encoder",
			change: func(form url.Values) {
				form.Set("encoder", "software")
				form.Set("bitrate", "")
			},
			check: func(t *testing.T, cfg config.Config) {
				if cfg.VideoConfig.Encoder != "software" || cfg.VideoConfig.Bitrate != 0 {
					t.Errorf("encoder, bitrate = %q, %d, want software, 0", cfg.VideoConfig.Encoder, cfg.VideoConfig.Bitrate)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, path := settingsHandler(t, defaultSettingsJSON)
			form := fullSettingsForm()
			tt.change(form)

			recorder := postSettings(t, handler, login(t, handler), form)

			if recorder.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
			}
			saved := parseSaved(t, path)
			tt.check(t, saved)
			if saved.WebConfig == nil || saved.WebConfig.Password != testPassword {
				t.Errorf("web_config changed: %+v", saved.WebConfig)
			}
		})
	}
}

func TestSettingsSaveAllFieldsThenShow(t *testing.T) {
	handler, _ := settingsHandler(t, defaultSettingsJSON)
	cookie := login(t, handler)

	postSettings(t, handler, cookie, fullSettingsForm())
	body := send(t, handler, http.MethodGet, "/settings", cookie, nil).Body.String()

	for name, want := range map[string]string{
		"video_source": "/dev/video2",
		"fps":          "25",
		"audio_device": "plughw:Device",
		"gps_device":   "/dev/ttyACM0",
	} {
		if input := formTag(t, body, "<input", name); !strings.Contains(input, `value="`+want+`"`) {
			t.Errorf("%s input = %q, want the saved value %q", name, input, want)
		}
	}
	for _, name := range []string{"audio_enabled", "gps_enabled"} {
		if box := formTag(t, body, "<input", name); !strings.Contains(box, "checked") {
			t.Errorf("%s is not checked after saving it on", name)
		}
	}
}

func TestSettingsInvalidFields(t *testing.T) {
	tests := []struct {
		name   string
		field  string
		value  string
		change func(url.Values)
	}{
		{name: "width not a number", field: "width", value: "wide"},
		{name: "width zero", field: "width", value: "0"},
		{name: "width negative", field: "width", value: "-1"},
		{name: "width empty", field: "width", value: ""},
		{name: "height not a number", field: "height", value: "tall"},
		{name: "height zero", field: "height", value: "0"},
		{name: "fps not a number", field: "fps", value: "fast"},
		{name: "fps zero", field: "fps", value: "0"},
		{name: "bitrate not a number", field: "bitrate", value: "lots"},
		{name: "bitrate negative with v4l2m2m", field: "bitrate", value: "-1"},
		{name: "bitrate too big", field: "bitrate", value: "3000000000"},
		{name: "unknown pixel format", field: "pixel_format", value: "RGB3"},
		{name: "unknown encoder", field: "encoder", value: "nvenc"},
		{name: "v4l2m2m without device", field: "encoder_device", value: ""},
		{name: "audio without device", field: "audio_device", value: ""},
		{name: "bad audio offset", field: "audio_offset", value: "soon"},
		{name: "unknown gps type", field: "gps_type", value: "usb"},
		{name: "gps without device", field: "gps_device", value: ""},
		{name: "unknown gps protocol", field: "gps_protocol", value: "nmea2"},
		{
			name:   "bad i2c address",
			field:  "gps_address",
			value:  "zz",
			change: func(form url.Values) { form.Set("gps_type", "i2c") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, path := settingsHandler(t, defaultSettingsJSON)
			before := readFile(t, path)
			form := fullSettingsForm()
			form.Set(tt.field, tt.value)
			if tt.change != nil {
				tt.change(form)
			}

			recorder := postSettings(t, handler, login(t, handler), form)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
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
			if input, found := tagWith(body, "<input", `name="`+tt.field+`"`); found {
				if !strings.Contains(input, `value="`+tt.value+`"`) {
					t.Errorf("%s input = %q, want the typed value %q kept", tt.field, input, tt.value)
				}
			}
			if box := formTag(t, body, "<input", "audio_enabled"); !strings.Contains(box, "checked") {
				t.Errorf("audio_enabled lost its typed state: %q", box)
			}
			if strings.Contains(body, testPassword) {
				t.Errorf("error page leaks the password:\n%s", body)
			}
		})
	}
}
