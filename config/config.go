package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DashcamTitle    string       `json:"dashcam_title"`
	OutputDirectory string       `json:"output_directory"`
	SpeedUnit       string       `json:"speed_unit"`
	VideoConfig     VideoConfig  `json:"video_config"`
	AudioConfig     *AudioConfig `json:"audio_config"`
	GPSConfig       *GPSConfig   `json:"gps_config"`
	WebConfig       *WebConfig   `json:"web_config"`
}

type VideoConfig struct {
	VideoSource     string `json:"video_source"` // camera - ie /dev/video0
	Width           uint32 `json:"width"`
	Height          uint32 `json:"height"`
	FrameRate       uint32 `json:"fps"`
	Segmented       bool   `json:"segmented"`
	SegmentDuration string `json:"segment_duration"`
	PixelFormat     string `json:"pixel_format"`
	Encoder         string `json:"encoder"`        // For now we make this hardcoded in config.
	EncoderDevice   string `json:"encoder_device"` // as above - should be auto-detected
	Bitrate         int32  `json:"bitrate"`
	Rotation        int    `json:"rotation"`
}

type AudioConfig struct {
	Device      string        `json:"device"`
	Offset      string        `json:"offset"`
	OffsetValue time.Duration `json:"-"`
	Gain        *int          `json:"gain"`
}

type GPSConfig struct {
	Type         string `json:"type"`
	Device       string `json:"device"`
	Address      string `json:"address"`
	AddressValue int    `json:"-"`        // a bit of cheating here
	Protocol     string `json:"protocol"` // ie, PMTK, ubx etc
	Aiding       *bool  `json:"aiding"`   // Ie, set time and/or last known location to speed up fix
}

type WebConfig struct {
	Listen   string `json:"listen"`
	Password string `json:"password"`
}

func ParseConfig(path string) (Config, error) {
	configFile, err := os.Open(path)

	if err != nil {
		return Config{}, fmt.Errorf("Unable to open config file: %w", err)
	}

	defer configFile.Close()

	config := Config{}

	err = json.NewDecoder(configFile).Decode(&config)

	if err != nil {
		return Config{}, fmt.Errorf("Could not parse config: %w", err)
	}

	switch config.SpeedUnit {
	case "mph", "km/h":
		//do nothing
	case "kmh", "":
		config.SpeedUnit = "km/h"
	default:
		return Config{}, fmt.Errorf("Unknown speedunit %q", config.SpeedUnit)
	}

	if config.OutputDirectory == "" {
		config.OutputDirectory = "videos"
	}

	if config.AudioConfig != nil {
		config.AudioConfig.Device = strings.TrimSpace(config.AudioConfig.Device)
		if config.AudioConfig.Device == "" {
			return Config{}, fmt.Errorf("Audio Device must not be empty")
		}
		if config.AudioConfig.Gain != nil {
			if !(*config.AudioConfig.Gain >= 0 && *config.AudioConfig.Gain <= 100) {
				return Config{}, fmt.Errorf("Gain is over 100 or below 0")
			}
		}

		if config.AudioConfig.Offset == "" {
			config.AudioConfig.Offset = "0"
		} else {
			offsetValue, err := time.ParseDuration(config.AudioConfig.Offset)

			if err != nil {
				return Config{}, fmt.Errorf("Could not parse offset value %q: %w", config.AudioConfig.Offset, err)
			}
			config.AudioConfig.OffsetValue = offsetValue
		}

	}

	if config.GPSConfig != nil {
		config.GPSConfig.Type = strings.ToLower(config.GPSConfig.Type)
		switch config.GPSConfig.Type {
		case "i2c":
			// pa1010d or other i2c gps's
			tempAddr, err := strconv.ParseUint(config.GPSConfig.Address, 0, 8)

			if err != nil {
				return Config{}, fmt.Errorf("Could not parse gps address: %w", err)
			}

			config.GPSConfig.AddressValue = int(tempAddr)
		case "serial":
			// ublox etc
		default:
			return Config{}, fmt.Errorf("Unknown GPS type %s", config.GPSConfig.Type)
		}

		if config.GPSConfig.Device == "" {
			return Config{}, fmt.Errorf("GPS device must not be empty")
		}

		config.GPSConfig.Protocol = strings.ToLower(config.GPSConfig.Protocol)
		switch config.GPSConfig.Protocol {
		case "", "pmtk":
			//Cool
		case "ubx":
			// Also cool

		default:
			return Config{}, fmt.Errorf("Unknown protocol %q", config.GPSConfig.Protocol)
		}

		// Set to true if nil. Setting it to false
		// should be an explicit and deliberate decision
		if config.GPSConfig.Aiding == nil {
			poop := true
			config.GPSConfig.Aiding = &poop
		}
	}

	if config.VideoConfig.Width == 0 {
		return Config{}, fmt.Errorf("Config.VideoConfig.Width cannot be zero")
	}

	if config.VideoConfig.Height == 0 {
		return Config{}, fmt.Errorf("Config.VideoConfig.Height cannot be zero")
	}

	if config.VideoConfig.FrameRate == 0 {
		return Config{}, fmt.Errorf("Config.VideoConfig.FrameRate cannot be zero")
	}

	if config.VideoConfig.Segmented {
		segmentDuration, err := config.GetSegmentDuration()

		if err != nil {
			return Config{}, err
		}

		if segmentDuration <= 0 {
			return Config{}, fmt.Errorf("Config.VideoConfig.SegmentDuration cannot be zero or negative")
		}
	}

	switch config.VideoConfig.PixelFormat {
	case "MJPG", "YU12":
		// Automatically accept these formats
	case "":
		// Set to mjpeg
		config.VideoConfig.PixelFormat = "MJPG"
	default:
		return Config{}, fmt.Errorf("Unrecognised PixelFormat")
	}

	switch config.VideoConfig.Rotation {
	case 0, 180:
	default:
		return Config{}, fmt.Errorf("Rotation must be 0 or 180, got %d", config.VideoConfig.Rotation)
	}

	switch config.VideoConfig.Encoder {
	case "v4l2m2m", "software":
		// Don't fail on this. This is for the pi
	case "":
		config.VideoConfig.Encoder = "software"
	default:
		return Config{}, fmt.Errorf("Unrecognised encoder")
	}

	if config.VideoConfig.Encoder == "v4l2m2m" {
		if config.VideoConfig.EncoderDevice == "" {
			return Config{}, fmt.Errorf("EncoderDevice must be set when using v4l2m2m")
		}
		if config.VideoConfig.Bitrate < 0 {
			return Config{}, fmt.Errorf("Bitrate cannot be negative using v4l2m2m")
		}
		if config.VideoConfig.Bitrate == 0 {
			if config.VideoConfig.Height >= 1080 {
				config.VideoConfig.Bitrate = 10_000_000
			} else {
				config.VideoConfig.Bitrate = 5_000_000
			}
		}
	}

	if config.WebConfig != nil {
		config.WebConfig.Listen = strings.TrimSpace(config.WebConfig.Listen)
		if config.WebConfig.Listen == "" {
			config.WebConfig.Listen = ":8080"
		}

		_, port, err := net.SplitHostPort(config.WebConfig.Listen)

		if err != nil {
			return Config{}, fmt.Errorf("Unable to parse listen: %w", err)
		}

		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return Config{}, fmt.Errorf("Unable to parse port: %w", err)
		}
		if p == 0 {
			return Config{}, errors.New("Got port zero")
		}

		if config.WebConfig.Password == "" {
			return Config{}, errors.New("You must set a password")
		}

		testOnlySpaces := strings.TrimSpace(config.WebConfig.Password)

		if testOnlySpaces == "" {
			return Config{}, errors.New("A password cant contain only spaces")
		}

	}

	return config, nil
}

func (c *Config) GetSegmentDuration() (time.Duration, error) {

	if !c.VideoConfig.Segmented {
		// In continous mode we don't use duration
		return 0, nil
	}

	duration, err := time.ParseDuration(c.VideoConfig.SegmentDuration)

	if err != nil {
		return 0, fmt.Errorf("Could not parse time duration: %w", err)
	}
	return duration, nil

}

func WriteConfig(path string, cfg Config) error {
	JSONConfig, err := json.MarshalIndent(cfg, "", "  ")

	if err != nil {
		return fmt.Errorf("Could not marshal config into json: %w", err)
	}

	f, err := os.CreateTemp(filepath.Dir(path), "config-*")
	if err != nil {
		return fmt.Errorf("Could not create temporary file: %w", err)
	}
	defer f.Close()

	_, err = f.Write(JSONConfig)
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("Unable to write config: %w", err)
	}

	err = f.Sync()

	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("Unable to sync file: %w", err)
	}

	err = f.Close()
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("Unable to close file: %w", err)
	}

	_, err = ParseConfig(f.Name())

	if err != nil {
		// Remove file if it wasnt correct
		os.Remove(f.Name())
		return fmt.Errorf("Unable to parse config: %w", err)
	}
	err = os.Rename(f.Name(), path)
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("Could not save config: %w", err)
	}
	return nil
}
