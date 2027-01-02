package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
)

func TestLocalTimeoutSettings(t *testing.T) {
	_, h, client := newTestServer(t)
	csrf := signIn(t, client, h.URL)
	url := h.URL + "/api/v1/ai/settings"
	save := func(provider string, seconds any) (int, []byte) {
		t.Helper()
		body := map[string]any{"provider": provider, "model": "example"}
		if provider == ai.ProviderLocal {
			body["base_url"], body["enabled"] = "http://localhost:11434", true
		}
		if seconds != nil {
			body["local_timeout_seconds"] = seconds
		}
		return request(t, client, http.MethodPut, url, csrf, body, nil)
	}
	checkTimeout := func(status int, body []byte, want int) {
		t.Helper()
		var config ai.Config
		if err := json.Unmarshal(body, &config); err != nil || status != http.StatusOK || config.LocalTimeoutSeconds != want {
			t.Fatalf("expected saved timeout %d, got HTTP %d %s", want, status, body)
		}
	}
	for _, valid := range []int{0, 1, ai.DefaultLocalTimeoutSeconds, ai.MaxLocalTimeoutSeconds} {
		status, body := save(ai.ProviderLocal, valid)
		checkTimeout(status, body, valid)
	}
	for _, invalid := range []any{-1, ai.MaxLocalTimeoutSeconds + 1, 0.5, "30"} {
		if status, _ := save(ai.ProviderLocal, invalid); status != http.StatusBadRequest {
			t.Fatalf("timeout %v returned HTTP %d", invalid, status)
		}
	}
	status, body := request(t, client, http.MethodGet, url, "", nil, nil)
	checkTimeout(status, body, ai.MaxLocalTimeoutSeconds)
	// Local settings survive a switch to a cloud provider, even if the caller
	// submits a different local timeout while editing the cloud settings.
	status, body = save("openai", 7)
	checkTimeout(status, body, ai.MaxLocalTimeoutSeconds)
	status, body = save(ai.ProviderLocal, nil)
	checkTimeout(status, body, 0)
}

func TestChangingLocalServerCommitsSettingsAndKeyTogether(t *testing.T) {
	dir := newTestDataDir(t)
	s, h, client := newTestServerIn(t, dir)
	csrf := signIn(t, client, h.URL)
	save := func(address, key string) int {
		t.Helper()
		status, _ := request(t, client, http.MethodPut, h.URL+"/api/v1/ai/settings", csrf, map[string]string{
			"provider": "local", "base_url": address, "api_key": key, "model": "example",
		}, nil)
		return status
	}
	if status := save("", "example-key"); status != http.StatusBadRequest {
		t.Fatalf("saving a local key without an address returned %d", status)
	}
	const original = "http://localhost:11434"
	if status := save(original, "example-key"); status != http.StatusOK {
		t.Fatalf("initial save returned %d", status)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "hub.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Fail each write in turn, after HTTP validation.
	for _, trigger := range []string{
		"BEFORE UPDATE ON records WHEN NEW.kind='config' AND NEW.id='ai'",
		"BEFORE DELETE ON secrets WHEN OLD.id='ai:local'",
	} {
		if _, err := db.Exec("CREATE TRIGGER fail_save " + trigger + " BEGIN SELECT RAISE(ABORT, 'write failed'); END"); err != nil {
			t.Fatal(err)
		}
		if status := save("http://localhost:1234", ""); status != http.StatusInternalServerError {
			t.Fatalf("failed write (%s) returned %d", trigger, status)
		}
		var cfg ai.Config
		if _, err := s.db.Get("config", "ai", &cfg); err != nil || cfg.BaseURL != original+"/v1" {
			t.Fatalf("previous settings lost: %+v %v", cfg, err)
		}
		if key, err := s.readSecret("ai:local"); err != nil || key != "example-key" {
			t.Fatal("previous credential lost after a failed settings write")
		}
		if _, err := db.Exec("DROP TRIGGER fail_save"); err != nil {
			t.Fatal(err)
		}
	}
}
