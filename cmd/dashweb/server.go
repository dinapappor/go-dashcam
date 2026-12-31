package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dinapappor/go-dashcam/config"
	"github.com/dinapappor/go-dashcam/recording"
)

type stats struct {
	Count       int
	Used        int64
	Free        int64
	Total       int64
	Oldest      time.Time
	UsedPercent int
}

type settingsForm struct {
	Title           string
	SpeedUnit       string
	OutputDirectory string

	VideoSource   string
	Width         string
	Height        string
	FPS           string
	Bitrate       string
	PixelFormat   string
	Rotation      string
	Encoder       string
	EncoderDevice string
	Segmented     bool
	Duration      string

	AudioEnabled bool
	AudioDevice  string
	AudioOffset  string
	AudioGain    string

	GPSEnabled  bool
	GPSType     string
	GPSDevice   string
	GPSAddress  string
	GPSProtocol string
	GPSAiding   bool

	Saved bool
	Error string
}

func restartDashcam() error {
	cmd := exec.Command("systemctl", "--user", "--no-block", "restart", "dashcam.service")

	out, err := cmd.CombinedOutput()

	if err != nil {
		return fmt.Errorf("%s: %w", out, err)
	}
	return nil
}

func formFromConfig(cfg config.Config) settingsForm {
	form := settingsForm{
		Title:           cfg.DashcamTitle,
		SpeedUnit:       cfg.SpeedUnit,
		OutputDirectory: cfg.OutputDirectory,
		VideoSource:     cfg.VideoConfig.VideoSource,
		Width:           strconv.FormatUint(uint64(cfg.VideoConfig.Width), 10),
		Height:          strconv.FormatUint(uint64(cfg.VideoConfig.Height), 10),
		FPS:             strconv.FormatUint(uint64(cfg.VideoConfig.FrameRate), 10),
		PixelFormat:     cfg.VideoConfig.PixelFormat,
		Rotation:        strconv.Itoa(cfg.VideoConfig.Rotation),
		Encoder:         cfg.VideoConfig.Encoder,
		EncoderDevice:   cfg.VideoConfig.EncoderDevice,
		Segmented:       cfg.VideoConfig.Segmented,
		Duration:        cfg.VideoConfig.SegmentDuration,
		GPSAiding:       true,
	}

	if cfg.VideoConfig.Bitrate != 0 {
		form.Bitrate = strconv.FormatInt(int64(cfg.VideoConfig.Bitrate), 10)
	}

	if cfg.AudioConfig != nil {
		form.AudioEnabled = true
		form.AudioDevice = cfg.AudioConfig.Device
		form.AudioOffset = cfg.AudioConfig.Offset
		if cfg.AudioConfig.Gain != nil {
			form.AudioGain = strconv.Itoa(*cfg.AudioConfig.Gain)
		}
	}

	if cfg.GPSConfig != nil {
		form.GPSEnabled = true
		form.GPSType = cfg.GPSConfig.Type
		form.GPSDevice = cfg.GPSConfig.Device
		form.GPSAddress = cfg.GPSConfig.Address
		form.GPSProtocol = cfg.GPSConfig.Protocol
		form.GPSAiding = cfg.GPSConfig.Aiding == nil || *cfg.GPSConfig.Aiding
	}

	return form
}

func formFromRequest(r *http.Request) settingsForm {
	return settingsForm{
		Title:           r.PostFormValue("dashcam_title"),
		SpeedUnit:       r.PostFormValue("speed_unit"),
		OutputDirectory: r.PostFormValue("output_directory"),
		VideoSource:     r.PostFormValue("video_source"),
		Width:           r.PostFormValue("width"),
		Height:          r.PostFormValue("height"),
		FPS:             r.PostFormValue("fps"),
		Bitrate:         r.PostFormValue("bitrate"),
		PixelFormat:     r.PostFormValue("pixel_format"),
		Rotation:        r.PostFormValue("rotation"),
		Encoder:         r.PostFormValue("encoder"),
		EncoderDevice:   r.PostFormValue("encoder_device"),
		Segmented:       r.PostFormValue("segmented") != "",
		Duration:        r.PostFormValue("segment_duration"),
		AudioEnabled:    r.PostFormValue("audio_enabled") != "",
		AudioDevice:     r.PostFormValue("audio_device"),
		AudioOffset:     r.PostFormValue("audio_offset"),
		AudioGain:       r.PostFormValue("audio_gain"),
		GPSEnabled:      r.PostFormValue("gps_enabled") != "",
		GPSType:         r.PostFormValue("gps_type"),
		GPSDevice:       r.PostFormValue("gps_device"),
		GPSAddress:      r.PostFormValue("gps_address"),
		GPSProtocol:     r.PostFormValue("gps_protocol"),
		GPSAiding:       r.PostFormValue("gps_aiding") != "",
	}
}

func parseSize(name, value string) (uint32, error) {
	number, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number above zero, got %q", name, value)
	}
	return uint32(number), nil
}

func applyForm(cfg *config.Config, form settingsForm) error {
	width, err := parseSize("Width", form.Width)
	if err != nil {
		return err
	}
	height, err := parseSize("Height", form.Height)
	if err != nil {
		return err
	}
	fps, err := parseSize("Frames per second", form.FPS)
	if err != nil {
		return err
	}

	var rotation int
	if form.Rotation != "" {
		rotation, err = strconv.Atoi(form.Rotation)
		if err != nil {
			return fmt.Errorf("Rotation must be 0 or 180, got %q", form.Rotation)
		}
	}

	var bitrate int64
	if form.Bitrate != "" {
		bitrate, err = strconv.ParseInt(form.Bitrate, 10, 32)
		if err != nil {
			return fmt.Errorf("Bitrate must be a whole number up to %d, got %q", int32(^uint32(0)>>1), form.Bitrate)
		}
	}

	cfg.DashcamTitle = form.Title
	cfg.SpeedUnit = form.SpeedUnit
	cfg.OutputDirectory = form.OutputDirectory
	cfg.VideoConfig = config.VideoConfig{
		VideoSource:     form.VideoSource,
		Width:           width,
		Height:          height,
		FrameRate:       fps,
		Segmented:       form.Segmented,
		SegmentDuration: form.Duration,
		PixelFormat:     form.PixelFormat,
		Rotation:        rotation,
		Encoder:         form.Encoder,
		EncoderDevice:   form.EncoderDevice,
		Bitrate:         int32(bitrate),
	}

	cfg.AudioConfig = nil
	if form.AudioEnabled {
		cfg.AudioConfig = &config.AudioConfig{
			Device: form.AudioDevice,
			Offset: form.AudioOffset,
		}
		if form.AudioGain != "" {
			gain, err := strconv.Atoi(form.AudioGain)
			if err != nil {
				return fmt.Errorf("Gain must be a whole number from 0 to 100, got %q", form.AudioGain)
			}
			cfg.AudioConfig.Gain = &gain
		}
	}

	cfg.GPSConfig = nil
	if form.GPSEnabled {
		aiding := form.GPSAiding
		cfg.GPSConfig = &config.GPSConfig{
			Type:     form.GPSType,
			Device:   form.GPSDevice,
			Address:  form.GPSAddress,
			Protocol: form.GPSProtocol,
			Aiding:   &aiding,
		}
	}

	return nil
}

//go:embed templates
var templateFiles embed.FS

//go:embed static
var staticFiles embed.FS

var pages = template.Must(
	template.New("").
		Funcs(template.FuncMap{"formatSize": formatSize}).
		ParseFS(templateFiles, "templates/*.html"),
)

func readStats(dir string) (stats, error) {
	statistics := stats{}

	recordings, err := listRecordingInfo(dir)
	if err != nil {
		return stats{}, fmt.Errorf("Could not list recordings: %w", err)
	}

	for _, r := range recordings {
		statistics.Used += r.Size
	}

	free, err := recording.FreeSpace(dir)

	if err != nil {
		return stats{}, fmt.Errorf("Could not get free space: %w", err)
	}

	statistics.Free = int64(free)

	total, err := recording.TotalSpace(dir)

	if err != nil {
		return stats{}, fmt.Errorf("Could not list total space: %w", err)
	}

	statistics.Total = int64(total)

	statistics.UsedPercent = usedPercent(int64(total), int64(free))
	statistics.Count = len(recordings)
	if len(recordings) > 0 {
		statistics.Oldest = recordings[len(recordings)-1].Time
	}
	return statistics, nil
}

func usedPercent(total int64, free int64) int {

	if total <= 0 {
		return 0
	}

	if free > total {
		return 0
	}

	if free <= 0 {
		return 100
	}

	retVal := (total - free) * 100 / total
	return int(retVal)
}

func writeRecordings(w http.ResponseWriter, dir string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	recordings, err := listRecordingInfo(dir)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, "No recordings")
		return
	}

	err = pages.ExecuteTemplate(w, "recordings.html", recordings)
	if err != nil {
		log.Printf("Could not render the recordings: %v", err)
	}
}

func recordingStatus(dir, name string) int {
	if !strings.HasPrefix(name, "dashcam_") || !strings.HasSuffix(name, ".mp4") {
		return http.StatusNotFound
	}
	if strings.Contains(name, "/") {
		return http.StatusNotFound
	}
	recordings, err := listRecordingInfo(dir)

	if err != nil {
		return http.StatusNotFound
	}

	for _, recording := range recordings {
		if recording.Name == name {
			if recording.Active {
				return http.StatusConflict
			} else {
				return http.StatusOK
			}
		}
	}

	return http.StatusNotFound
}

func newHandler(cfg config.Config, cfgPath string, restart func() error) http.Handler {

	var sessionMutex sync.Mutex
	sessions := map[string]bool{}

	mux := http.NewServeMux()

	mux.Handle("GET /static/", http.FileServerFS(staticFiles))

	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		err := pages.ExecuteTemplate(w, "login.html", nil)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Unable to execute template: %v", err)
			return
		}
	})

	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, r *http.Request) {
		current, err := config.ParseConfig(cfgPath)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Unable to read config: %v", err)
			return
		}
		form := formFromConfig(current)
		form.Saved = r.URL.Query().Get("saved") == "1"
		err = pages.ExecuteTemplate(w, "settings.html", form)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Unable to execute template: %v", err)
			return
		}
	})
	mux.HandleFunc("POST /settings", func(w http.ResponseWriter, r *http.Request) {
		current, err := config.ParseConfig(cfgPath)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Unable to read config: %v", err)
			return
		}

		form := formFromRequest(r)

		err = applyForm(&current, form)
		if err == nil {
			err = config.WriteConfig(cfgPath, current)
		}
		if err != nil {
			log.Printf("Unable to save settings: %v", err)
			form.Error = err.Error()
			w.WriteHeader(http.StatusBadRequest)
			err = pages.ExecuteTemplate(w, "settings.html", form)
			if err != nil {
				log.Printf("Unable to execute template: %v", err)
			}
			return
		}
		// Restart dashcam if it saving succeeds
		err = restart()
		if err != nil {
			log.Printf("Saved, but could not restart dashcam: %v", err)
			form.Error = "Saved, but could not restart dashcam"
			w.WriteHeader(http.StatusInternalServerError)
			err = pages.ExecuteTemplate(w, "settings.html", form)
			if err != nil {
				log.Printf("Unable to execute template: %v", err)
			}
			return
		}
		http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
	})

	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		if cfg.WebConfig == nil {
			w.WriteHeader(http.StatusUnauthorized)
			log.Printf("Password unconfigured")
			return
		}

		if len(cfg.WebConfig.Password) == 0 {
			w.WriteHeader(http.StatusUnauthorized)

			err := pages.ExecuteTemplate(w, "login.html", "Wrong password")
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				log.Printf("Unable to execute template: %v", err)
			}
			return

		}
		configuredPassword := []byte(cfg.WebConfig.Password)

		enteredPassword := []byte(r.FormValue("password"))

		if subtle.ConstantTimeCompare(configuredPassword, enteredPassword) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			err := pages.ExecuteTemplate(w, "login.html", "Wrong password")
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				log.Printf("Unable to execute template: %v", err)
			}
			return
		}

		sessionToken := rand.Text() + rand.Text()

		sessionMutex.Lock()
		sessions[sessionToken] = true
		sessionMutex.Unlock()

		http.SetCookie(w, &http.Cookie{
			Name:     "session",
			Value:    sessionToken,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})

		http.Redirect(w, r, "/", http.StatusSeeOther)

	})

	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("session")
		if err == nil {
			sessionMutex.Lock()
			delete(sessions, cookie.Value)
			sessionMutex.Unlock()
		}

		http.SetCookie(w, &http.Cookie{
			Name:     "session",
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})

	mux.HandleFunc("DELETE /video/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		status := recordingStatus(cfg.OutputDirectory, name)
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}

		err := os.Remove(filepath.Join(cfg.OutputDirectory, name))

		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeRecordings(w, cfg.OutputDirectory)
	})

	mux.HandleFunc("GET /play/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		status := recordingStatus(cfg.OutputDirectory, name)
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		err := pages.ExecuteTemplate(w, "play.html", name)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Unable to execute template: %v", err)
			return
		}
	})

	mux.HandleFunc("GET /video/{name}", func(w http.ResponseWriter, r *http.Request) {

		name := r.PathValue("name")

		status := recordingStatus(cfg.OutputDirectory, name)
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		if r.URL.Query().Get("download") == "1" {
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", name))
		}
		http.ServeFile(w, r, filepath.Join(cfg.OutputDirectory, name))
	})

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		err := pages.ExecuteTemplate(w, "index.html", nil)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Could not Execute template: %v", err)
			return
		}
	})

	mux.HandleFunc("GET /recordings", func(w http.ResponseWriter, r *http.Request) {
		err := pages.ExecuteTemplate(w, "recordings_page.html", nil)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Could not Execute template: %v", err)
			return
		}
	})

	mux.HandleFunc("GET /recordings/list", func(w http.ResponseWriter, r *http.Request) {
		writeRecordings(w, cfg.OutputDirectory)
	})

	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")

		statistics, err := readStats(cfg.OutputDirectory)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			log.Printf("Could not read stats: %v", err)
			return
		}

		err = pages.ExecuteTemplate(w, "stats.html", statistics)
		if err != nil {
			log.Printf("Could not render the stats: %v", err)
		}
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/static/") {
			mux.ServeHTTP(w, r)
			return
		}

		loggedIn := false
		cookie, err := r.Cookie("session")
		if err == nil && cookie.Value != "" {
			sessionMutex.Lock()
			loggedIn = sessions[cookie.Value]
			sessionMutex.Unlock()
		}

		if !loggedIn {
			if r.Header.Get("HX-Request") != "" {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		mux.ServeHTTP(w, r)
	})
}

func serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{Handler: handler}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return err
	}

	err := <-serveErr
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func main() {
	configFile := flag.String("config", "dashcam_config.json", "Config file to use")
	flag.Parse()

	cfg, err := config.ParseConfig(*configFile)

	if err != nil {
		log.Printf("Could not open configfile: %v", err)
		return
	}

	if cfg.WebConfig == nil {
		log.Printf("WebConfig empty, bailing")
		return
	}

	listener, err := net.Listen("tcp", cfg.WebConfig.Listen)
	if err != nil {
		log.Printf("Could not start listener: %v", err)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	err = serve(ctx, listener, newHandler(cfg, *configFile, restartDashcam))
	if err != nil {
		log.Printf("Could not start server: %v", err)
		return
	}
}
