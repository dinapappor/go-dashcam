package main

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func noRestart() error {
	return nil
}

func TestSettingsSaveRestarts(t *testing.T) {
	path := writeSettingsConfig(t, defaultSettingsJSON)
	calls := 0
	titleAtRestart := ""
	handler := newHandler(testConfig(t.TempDir()), path, func() error {
		calls++
		titleAtRestart = parseSaved(t, path).DashcamTitle
		return nil
	})

	recorder := postSettings(t, handler, login(t, handler), validSettingsForm())

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if location := recorder.Header().Get("Location"); location != "/settings?saved=1" {
		t.Errorf("Location = %q, want %q", location, "/settings?saved=1")
	}
	if calls != 1 {
		t.Errorf("restart called %d times, want 1", calls)
	}
	if titleAtRestart != "New Title" {
		t.Errorf("title in config file at restart = %q, want %q: save before restarting", titleAtRestart, "New Title")
	}
}

func TestSettingsRestartNotCalled(t *testing.T) {
	tests := []struct {
		name     string
		missing  bool
		loggedIn bool
		method   string
		change   func(url.Values)
		wantCode int
	}{
		{
			name:     "invalid form",
			loggedIn: true,
			method:   http.MethodPost,
			change:   func(form url.Values) { form.Set("speed_unit", "knots") },
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "missing config file",
			missing:  true,
			loggedIn: true,
			method:   http.MethodPost,
			wantCode: http.StatusInternalServerError,
		},
		{
			name:     "not logged in",
			method:   http.MethodPost,
			wantCode: http.StatusSeeOther,
		},
		{
			name:     "only viewing the page",
			loggedIn: true,
			method:   http.MethodGet,
			wantCode: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeSettingsConfig(t, defaultSettingsJSON)
			if tt.missing {
				path = filepath.Join(t.TempDir(), "missing.json")
			}
			calls := 0
			handler := newHandler(testConfig(t.TempDir()), path, func() error {
				calls++
				return nil
			})
			var cookie *http.Cookie
			if tt.loggedIn {
				cookie = login(t, handler)
			}
			form := validSettingsForm()
			if tt.change != nil {
				tt.change(form)
			}

			code := 0
			if tt.method == http.MethodPost {
				code = postSettings(t, handler, cookie, form).Code
			} else {
				code = send(t, handler, tt.method, "/settings", cookie, nil).Code
			}

			if code != tt.wantCode {
				t.Errorf("status = %d, want %d", code, tt.wantCode)
			}
			if calls != 0 {
				t.Errorf("restart called %d times, want 0", calls)
			}
		})
	}
}

func TestSettingsRestartFails(t *testing.T) {
	path := writeSettingsConfig(t, defaultSettingsJSON)
	calls := 0
	handler := newHandler(testConfig(t.TempDir()), path, func() error {
		calls++
		return errors.New("unit not found")
	})

	recorder := postSettings(t, handler, login(t, handler), validSettingsForm())

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d:\n%s", recorder.Code, http.StatusInternalServerError, recorder.Body.String())
	}
	if calls != 1 {
		t.Errorf("restart called %d times, want 1", calls)
	}
	if title := parseSaved(t, path).DashcamTitle; title != "New Title" {
		t.Errorf("saved title = %q, want %q", title, "New Title")
	}

	body := recorder.Body.String()
	if _, found := tagWith(body, "<p", "text-danger"); !found {
		t.Errorf("page shows no text-danger error:\n%s", body)
	}
	if !strings.Contains(body, "Saved, but could not restart dashcam") {
		t.Errorf("page does not say the restart failed:\n%s", body)
	}
	if strings.Contains(body, "alert-success") {
		t.Errorf("page shows the success message after a failed restart:\n%s", body)
	}
	if title := formTag(t, body, "<input", "dashcam_title"); !strings.Contains(title, `value="New Title"`) {
		t.Errorf("dashcam_title input = %q, want the saved value", title)
	}
	if strings.Contains(body, testPassword) {
		t.Errorf("error page leaks the password:\n%s", body)
	}
}

func fakeSystemctl(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\n"+script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestRestartDashcam(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_SYSTEMCTL_ARGS", argsFile)
	fakeSystemctl(t, `echo "$*" >> "$FAKE_SYSTEMCTL_ARGS"`+"\n")

	if err := restartDashcam(); err != nil {
		t.Fatalf("restartDashcam() = %v, want nil", err)
	}

	want := "--user --no-block restart dashcam.service\n"
	if got := readFile(t, argsFile); got != want {
		t.Errorf("systemctl arguments = %q, want %q", got, want)
	}
}

func TestRestartDashcamFails(t *testing.T) {
	fakeSystemctl(t, "echo 'Unit dashcam.service not found.' >&2\nexit 5\n")

	err := restartDashcam()

	if err == nil {
		t.Fatal("restartDashcam() = nil, want an error")
	}
	if !strings.Contains(err.Error(), "Unit dashcam.service not found.") {
		t.Errorf("error = %q, want it to include what systemctl printed", err)
	}
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) {
		t.Errorf("error = %v, want it to wrap *exec.ExitError", err)
	}
}

func TestRestartDashcamMissingSystemctl(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	if err := restartDashcam(); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("restartDashcam() = %v, want an error wrapping exec.ErrNotFound", err)
	}
}
