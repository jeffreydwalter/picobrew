package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

func localModelServer(t *testing.T, seen *[]string) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Header.Get("Authorization"))
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"small:4b"}]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if n := bytes.Count(body, []byte(`\"elapsed_ms\"`)); n < 100 || n > localSampleLimit || !bytes.Contains(body, []byte(`\"elapsed_ms\":520,`)) {
			t.Errorf("sent %d samples to a local model", n)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Rinse the keg first."},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestLocalAIWorksWithoutAKey(t *testing.T) {
	s, h, c := newTestServer(t)
	csrf := signIn(t, c, h.URL)
	if _, err := s.db.Put("brew", "finished", domain.Brew{ID: "finished"}, 0); err != nil {
		t.Fatal(err)
	}
	samples := make([]domain.Sample, 521)
	for i := range samples {
		samples[i] = domain.Sample{ElapsedMS: int64(i), Source: "test"}
	}
	if err := s.db.AppendSamples("finished", samples); err != nil {
		t.Fatal(err)
	}
	var seen []string
	local := localModelServer(t, &seen)

	status, p := request(t, c, "POST", h.URL+"/api/v1/ai/models", csrf, map[string]any{"provider": "local", "base_url": local.URL}, nil)
	if status != 200 || !bytes.Contains(p, []byte("small:4b")) {
		t.Fatalf("list models: %d %s", status, p)
	}
	status, p = request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, map[string]any{"provider": "local", "base_url": local.URL + "/", "model": "small:4b", "enabled": true}, nil)
	var cfg ai.Config
	if err := json.Unmarshal(p, &cfg); err != nil || status != 200 || cfg.BaseURL != local.URL+"/v1" || cfg.KeyConfigured || !cfg.Enabled {
		t.Fatalf("save: %d %s", status, p)
	}
	status, p = request(t, c, "POST", h.URL+"/api/v1/ai/assist", csrf, map[string]any{"mode": "analysis", "brew_id": "finished", "prompt": "What should I do first?"}, nil)
	if status != 200 || !bytes.Contains(p, []byte("Rinse the keg first.")) {
		t.Fatalf("assist: %d %s", status, p)
	}
	for _, header := range seen {
		if header != "" {
			t.Errorf("sent a key that was not configured: %q", header)
		}
	}
}

func TestLocalAIKeyStaysWithItsAddress(t *testing.T) {
	s, h, c := newTestServer(t)
	csrf := signIn(t, c, h.URL)
	var first, second []string
	a, b := localModelServer(t, &first), localModelServer(t, &second)
	save := func(body map[string]any) (int, []byte) {
		t.Helper()
		body["provider"] = "local"
		return request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, body, nil)
	}
	if status, p := save(map[string]any{"base_url": a.URL, "model": "small:4b", "enabled": true, "api_key": "first-key"}); status != 200 || bytes.Contains(p, []byte("first-key")) {
		t.Fatalf("save: %d %s", status, p)
	}
	for _, address := range []string{"", a.URL, b.URL} {
		if status, p := request(t, c, "POST", h.URL+"/api/v1/ai/models", csrf, map[string]any{"provider": "local", "base_url": address}, nil); status != 200 {
			t.Fatalf("models at %q: %d %s", address, status, p)
		}
	}
	if len(first) != 2 || first[0] != "Bearer first-key" || first[1] != "Bearer first-key" {
		t.Errorf("saved server received %q", first)
	}
	if len(second) != 1 || second[0] != "" {
		t.Errorf("another server received %q", second)
	}

	// Another provider keeps the address. A rejected save keeps the key.
	if status, p := request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, map[string]any{"provider": "openai"}, nil); status != 200 || !bytes.Contains(p, []byte(a.URL)) {
		t.Fatalf("switch provider: %d %s", status, p)
	}
	if status, _ := save(map[string]any{"base_url": b.URL, "enabled": true}); status != 400 {
		t.Fatalf("saved without a model: %d", status)
	}
	if _, err := s.db.GetSecret("ai:local"); err != nil {
		t.Fatalf("a rejected save removed the key: %v", err)
	}
	if status, p := save(map[string]any{"base_url": b.URL, "model": "small:4b", "enabled": true}); status != 200 || !bytes.Contains(p, []byte(`"key_configured":false`)) {
		t.Fatalf("change address: %d %s", status, p)
	}
	if _, err := s.db.GetSecret("ai:local"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("kept the previous server's key: %v", err)
	}
}

func TestLocalAIRejectsInvalidSettings(t *testing.T) {
	_, h, c := newTestServer(t)
	csrf := signIn(t, c, h.URL)
	for _, body := range []map[string]any{
		{"provider": "local", "enabled": true, "model": "small:4b"},
		{"provider": "local", "enabled": true, "model": "small:4b", "base_url": "192.168.1.20:11434"},
		{"provider": "local", "enabled": true, "base_url": "http://192.168.1.20:11434"},
		{"provider": "local", "auth_mode": "subscription", "base_url": "http://192.168.1.20:11434"},
	} {
		if status, p := request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, body, nil); status != 400 {
			t.Errorf("accepted %v: %d %s", body, status, p)
		}
	}
	if status, p := request(t, c, "POST", h.URL+"/api/v1/ai/models", csrf, map[string]any{"provider": "local"}, nil); status != 400 {
		t.Errorf("listed models without an address: %d %s", status, p)
	}
}

func TestGeneratedBoilLabeledAsMashIsCorrected(t *testing.T) {
	for _, test := range []struct {
		steps string
		want  bool
	}{
		{`{"name":"Mash","kind":"mash","target_c":66,"minutes":60},{"name":"Boil","kind":"mash","target_c":95,"minutes":60}`, true},
		{`{"name":"Mash","kind":"mash","target_c":66,"minutes":60},{"name":"Mash out","kind":"mash","target_c":76,"minutes":10}`, false},
	} {
		raw := `{"name":"Stout","batch_liters":9.4635,"efficiency":50,"source_yeast":"Irish Ale","ingredients":[{"name":"Pale malt","kind":"fermentable","amount":2,"unit":"kg"},{"name":"Fuggles","kind":"hop","use":"boil","minutes":60,"amount":20,"unit":"g"}],"steps":[` + test.steps + `]}`
		var draft domain.Recipe
		if err := json.Unmarshal([]byte(raw), &draft); err != nil {
			t.Fatal(err)
		}
		correctGeneratedBoil(&draft)
		err := validateGeneratedRecipe(draft, "", nil)
		if (err == nil) != test.want {
			t.Fatalf("%s: %v", test.steps, err)
		}
		if test.want && draft.Steps[len(draft.Steps)-1].Kind != "boil" {
			t.Fatalf("steps = %+v", draft.Steps)
		}
	}
}
