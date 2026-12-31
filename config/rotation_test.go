package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseConfigRotation(t *testing.T) {
	tests := []struct {
		name    string
		field   string
		want    int
		wantErr bool
	}{
		{name: "missing means 0", field: "", want: 0},
		{name: "0", field: `,"rotation":0`, want: 0},
		{name: "180", field: `,"rotation":180`, want: 180},
		{name: "90", field: `,"rotation":90`, wantErr: true},
		{name: "negative", field: `,"rotation":-180`, wantErr: true},
		{name: "360", field: `,"rotation":360`, wantErr: true},
		{name: "text", field: `,"rotation":"180"`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			contents := `{"video_config":{"width":1280,"height":720,"fps":30` + tt.field + `}}`
			err := os.WriteFile(path, []byte(contents), 0600)
			if err != nil {
				t.Fatal(err)
			}

			cfg, err := ParseConfig(path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if cfg.VideoConfig.Rotation != tt.want {
				t.Errorf("Rotation = %d, want %d", cfg.VideoConfig.Rotation, tt.want)
			}

			err = WriteConfig(path, cfg)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := ParseConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			if saved.VideoConfig.Rotation != tt.want {
				t.Errorf("Rotation after saving = %d, want %d", saved.VideoConfig.Rotation, tt.want)
			}
		})
	}
}
