package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const fullConfigJSON = `{
	"dashcam_title": "Test Dashcam",
	"output_directory": "/var/dashcam",
	"speed_unit": "mph",
	"video_config": {"video_source": "/dev/video0", "width": 1920, "height": 1080, "fps": 30, "segmented": true, "segment_duration": "1m", "pixel_format": "YU12", "encoder": "v4l2m2m", "encoder_device": "/dev/video11", "bitrate": 8000000},
	"audio_config": {"device": "plughw:Device", "offset": "110ms"},
	"gps_config": {"type": "serial", "device": "/dev/ttyACM0", "protocol": "ubx", "aiding": false},
	"web_config": {"listen": ":8080", "password": "hunter2"}
}`

func parsedFullConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := ParseConfig(writeConfigFile(t, fullConfigJSON))
	if err != nil {
		t.Fatalf("ParseConfig(full config) error = %v", err)
	}
	return cfg
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestWriteConfigRoundTrip(t *testing.T) {
	want := parsedFullConfig(t)
	path := filepath.Join(t.TempDir(), "config.json")

	if err := WriteConfig(path, want); err != nil {
		t.Fatalf("WriteConfig() error = %v", err)
	}

	got, err := ParseConfig(path)
	if err != nil {
		t.Fatalf("ParseConfig() after write error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch\n got: %+v\nwant: %+v", got, want)
	}
}

func TestWriteConfigMinimalRoundTrip(t *testing.T) {
	want, err := ParseConfig(writeConfigFile(t, `{"video_config":{"width":1280,"height":720,"fps":30}}`))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")

	if err := WriteConfig(path, want); err != nil {
		t.Fatalf("WriteConfig() error = %v", err)
	}

	got, err := ParseConfig(path)
	if err != nil {
		t.Fatalf("ParseConfig() after write error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch\n got: %+v\nwant: %+v", got, want)
	}
	if got.AudioConfig != nil || got.GPSConfig != nil || got.WebConfig != nil {
		t.Fatalf("optional sections should stay nil, got audio=%v gps=%v web=%v", got.AudioConfig, got.GPSConfig, got.WebConfig)
	}
}

func TestWriteConfigIndentedJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := WriteConfig(path, parsedFullConfig(t)); err != nil {
		t.Fatalf("WriteConfig() error = %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(data) {
		t.Fatalf("file is not valid JSON: %s", data)
	}
	if strings.Count(string(data), "\n") < 5 {
		t.Fatalf("file is not indented: %s", data)
	}
}

func TestWriteConfigPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := WriteConfig(path, parsedFullConfig(t)); err != nil {
		t.Fatalf("WriteConfig() error = %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
}

func TestWriteConfigReplacesExisting(t *testing.T) {
	path := writeConfigFile(t, `{"dashcam_title":"Old","video_config":{"width":640,"height":480,"fps":15}}`)
	want := parsedFullConfig(t)

	if err := WriteConfig(path, want); err != nil {
		t.Fatalf("WriteConfig() error = %v", err)
	}

	got, err := ParseConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.DashcamTitle != "Test Dashcam" {
		t.Fatalf("DashcamTitle = %q, want %q", got.DashcamTitle, "Test Dashcam")
	}
	if names := dirEntries(t, filepath.Dir(path)); len(names) != 1 || names[0] != "config.json" {
		t.Fatalf("dir entries = %v, want only config.json", names)
	}
}

func TestWriteConfigInvalidKeepsOldFile(t *testing.T) {
	const old = `{"dashcam_title":"Old","video_config":{"width":640,"height":480,"fps":15}}`

	tests := []struct {
		name   string
		change func(*Config)
	}{
		{"zero width", func(c *Config) { c.VideoConfig.Width = 0 }},
		{"zero fps", func(c *Config) { c.VideoConfig.FrameRate = 0 }},
		{"bad speed unit", func(c *Config) { c.SpeedUnit = "knots" }},
		{"bad segment duration", func(c *Config) { c.VideoConfig.SegmentDuration = "soon" }},
		{"empty password", func(c *Config) { c.WebConfig.Password = "" }},
		{"spaces password", func(c *Config) { c.WebConfig.Password = "   " }},
		{"bad listen", func(c *Config) { c.WebConfig.Listen = "nope" }},
		{"empty audio device", func(c *Config) { c.AudioConfig.Device = "" }},
		{"bad gps type", func(c *Config) { c.GPSConfig.Type = "carrier pigeon" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfigFile(t, old)
			cfg := parsedFullConfig(t)
			tt.change(&cfg)

			if err := WriteConfig(path, cfg); err == nil {
				t.Fatal("WriteConfig() error = nil, want error")
			}

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != old {
				t.Fatalf("old file changed:\n%s", data)
			}
			if names := dirEntries(t, filepath.Dir(path)); len(names) != 1 || names[0] != "config.json" {
				t.Fatalf("dir entries = %v, want only config.json (temp file left behind?)", names)
			}
		})
	}
}

func TestWriteConfigMissingDirectory(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "missing", "config.json")

	if err := WriteConfig(path, parsedFullConfig(t)); err == nil {
		t.Fatal("WriteConfig() error = nil, want error")
	}
	if names := dirEntries(t, parent); len(names) != 0 {
		t.Fatalf("parent dir entries = %v, want none", names)
	}
}
