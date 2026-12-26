package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeGainConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseConfigAudioGain(t *testing.T) {
	tests := []struct {
		name    string
		gain    string
		want    int
		wantNil bool
		wantErr bool
	}{
		{name: "missing gain stays unset", gain: "", wantNil: true},
		{name: "null gain stays unset", gain: `,"gain":null`, wantNil: true},
		{name: "zero is a real value", gain: `,"gain":0`, want: 0},
		{name: "middle", gain: `,"gain":75`, want: 75},
		{name: "highest", gain: `,"gain":100`, want: 100},
		{name: "below zero is rejected", gain: `,"gain":-1`, wantErr: true},
		{name: "above 100 is rejected", gain: `,"gain":101`, wantErr: true},
		{name: "fraction is rejected", gain: `,"gain":7.5`, wantErr: true},
		{name: "string is rejected", gain: `,"gain":"75"`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			contents := `{"video_config":{"width":1280,"height":720,"fps":30},"audio_config":{"device":"hw:1"` + tt.gain + `}}`
			cfg, err := ParseConfig(writeGainConfig(t, contents))

			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected gain error, got %+v", cfg.AudioConfig)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseConfig: %v", err)
			}
			if cfg.AudioConfig == nil {
				t.Fatal("AudioConfig is nil")
			}
			if tt.wantNil {
				if cfg.AudioConfig.Gain != nil {
					t.Errorf("Gain = %d, want nil", *cfg.AudioConfig.Gain)
				}
				return
			}
			if cfg.AudioConfig.Gain == nil {
				t.Fatalf("Gain = nil, want %d", tt.want)
			}
			if *cfg.AudioConfig.Gain != tt.want {
				t.Errorf("Gain = %d, want %d", *cfg.AudioConfig.Gain, tt.want)
			}
		})
	}
}

func TestWriteConfigKeepsGain(t *testing.T) {
	contents := `{"video_config":{"width":1280,"height":720,"fps":30},"audio_config":{"device":"hw:1","gain":0}}`
	cfg, err := ParseConfig(writeGainConfig(t, contents))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}

	path := filepath.Join(t.TempDir(), "saved.json")
	if err := WriteConfig(path, cfg); err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}
	saved, err := ParseConfig(path)
	if err != nil {
		t.Fatalf("ParseConfig after saving: %v", err)
	}

	if saved.AudioConfig == nil || saved.AudioConfig.Gain == nil {
		t.Fatalf("gain 0 was lost when saving: %+v", saved.AudioConfig)
	}
	if *saved.AudioConfig.Gain != 0 {
		t.Errorf("Gain = %d after saving, want 0", *saved.AudioConfig.Gain)
	}
}
