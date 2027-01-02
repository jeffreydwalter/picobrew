package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/device"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

func TestAIMonitorIsOptInBoundedAndStoresAdvice(t *testing.T) {
	s, h, c := newTestServer(t)
	csrf := signIn(t, c, h.URL)
	simulator := device.NewSimulator("demo-pro", "pico-pro")
	installTestDevice(t, s, "busy", simulator)
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer test-ai-key" {
			t.Error("missing provider key")
		}
		var wire map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(wire["messages"], []byte("test-ai-key")) {
			t.Error("credential leaked into AI context")
		}
		if _, ok := wire["tools"]; ok {
			t.Error("AI was granted tools")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "Recorded temperature is near target. Continue observing."}}}})
	}))
	defer provider.Close()
	s.aiClient = ai.New()
	s.aiClient.OpenAIURL = provider.URL
	s.monitorTick(context.Background())
	if calls != 0 {
		t.Fatal("monitor called provider before configuration")
	}
	status, p := request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, map[string]any{"provider": "openai", "model": "chosen-model", "api_key": "test-ai-key", "enabled": true, "monitor_enabled": false}, nil)
	if status != 200 {
		t.Fatalf("settings %d %s", status, p)
	}
	s.monitorTick(context.Background())
	if calls != 0 {
		t.Fatal("monitor ran without opt-in")
	}
	status, p = request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, map[string]any{"provider": "openai", "model": "chosen-model", "enabled": true, "monitor_enabled": true}, nil)
	if status != 200 {
		t.Fatalf("settings %d %s", status, p)
	}
	s.monitorTick(context.Background())
	if calls != 0 {
		t.Fatal("legacy global flag enabled monitoring without consent for this brew")
	}
	status, p = request(t, c, "GET", h.URL+"/api/v1/devices/busy/ai-monitor", csrf, nil, nil)
	var current aiMonitorStatus
	if status != 200 || json.Unmarshal(p, &current) != nil || current.CurrentBrewID == "" || !current.Configured || current.Enabled {
		t.Fatalf("current brew: %d %s", status, p)
	}
	status, p = request(t, c, "PUT", h.URL+"/api/v1/devices/busy/ai-monitor", csrf, map[string]any{"enabled": true, "brew_id": current.CurrentBrewID}, nil)
	if status != 200 {
		t.Fatalf("explicit brew consent: %d %s", status, p)
	}
	s.monitorTick(context.Background())
	s.monitorTick(context.Background())
	if calls != 1 {
		t.Fatalf("five minute monitor limit did not hold: %d calls", calls)
	}
	status, p = request(t, c, "GET", h.URL+"/api/v1/ai/advice?device_id=busy", csrf, nil, nil)
	if status != 200 {
		t.Fatalf("advice %d %s", status, p)
	}
	var out []adviceRecord
	if err := json.Unmarshal(p, &out); err != nil || len(out) != 1 || out[0].Status != "complete" || out[0].Text == "" || out[0].BrewID != current.CurrentBrewID {
		t.Fatalf("missing visible advice: %s (%v)", p, err)
	}
	// A monitor tick does not issue stop/encoder/temperature commands.
	st, err := simulator.Status(context.Background())
	if err != nil || !st.Busy || st.Stopped {
		t.Fatalf("monitor changed machine: %+v %v", st, err)
	}
}

func TestInvalidAIRecipeIsNeverSaved(t *testing.T) {
	s, h, c := newTestServer(t)
	csrf := signIn(t, c, h.URL)
	var reply string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer provider.Close()
	s.aiClient = ai.New()
	s.aiClient.OpenAIURL = provider.URL
	status, p := request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, map[string]any{"provider": "openai", "model": "m", "api_key": "test-ai-key", "enabled": true}, nil)
	if status != 200 {
		t.Fatal(status, string(p))
	}
	for _, tc := range []struct{ answer, code, want string }{
		{"", "ai_provider", "the provider returned no text"},
		{"private-model-output", "ai_recipe", "did not include a structured recipe"},
		{`{"recipe":null}`, "ai_recipe", "did not include a structured recipe"},
		{`{"recipe":{"private-model-output":true}}`, "ai_recipe", "failed brewing validation"},
	} {
		reply = tc.answer
		status, p = request(t, c, "POST", h.URL+"/api/v1/ai/assist", csrf, map[string]string{"mode": "recipe", "prompt": "Draft a recipe"}, nil)
		if status != 502 || !strings.Contains(string(p), `"code":"`+tc.code+`"`) || !strings.Contains(string(p), tc.want) || strings.Contains(string(p), "private-model-output") {
			t.Fatalf("recipe error: %d %s", status, p)
		}
	}
	status, p = request(t, c, "GET", h.URL+"/api/v1/ai/advice?mode=recipe", csrf, nil, nil)
	if status != 200 || !strings.Contains(string(p), "failed brewing validation") || strings.Contains(string(p), "private-model-output") {
		t.Fatalf("recipe advice: %d %s", status, p)
	}
	records, err := s.db.List("recipe")
	if err != nil || len(records) != 0 {
		t.Fatal("AI wrote an unreviewed recipe", err)
	}
}

func TestAIProviderFailureIdentifiesTheRequestedAction(t *testing.T) {
	s, client, base, csrf, adapter, _ := aiMonitorFixture(t)
	physicalBrew(t, adapter, "brew")
	brewID := readAIMonitor(t, client, base, csrf).CurrentBrewID
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-provider-error", http.StatusServiceUnavailable)
	}))
	t.Cleanup(provider.Close)
	s.aiClient.OpenAIURL = provider.URL
	for _, tc := range []struct {
		input ai.Request
		want  string
	}{
		{ai.Request{Mode: "recipe"}, "Recipe draft unavailable"},
		{ai.Request{Mode: "board"}, "Guest board design unavailable"},
		{ai.Request{Mode: "live", BrewID: brewID, DeviceID: "machine"}, "Live brew advice unavailable"},
		{ai.Request{Mode: "analysis", BrewID: brewID}, "Recorded brew analysis unavailable"},
	} {
		status, body := request(t, client, "POST", base+"/api/v1/ai/assist", csrf, tc.input, nil)
		if status != 502 || !bytes.Contains(body, []byte(`"code":"ai_provider"`)) || !bytes.Contains(body, []byte(tc.want)) || !bytes.Contains(body, []byte("HTTP 503")) || bytes.Contains(body, []byte("private-provider-error")) {
			t.Errorf("%s upstream failure: %d %s", tc.input.Mode, status, body)
		}
	}
	provider.Close()
	status, body := request(t, client, "POST", base+"/api/v1/ai/assist", csrf, ai.Request{Mode: "board"}, nil)
	if status != 502 || !bytes.Contains(body, []byte(`"code":"ai_provider"`)) || !bytes.Contains(body, []byte("could not be reached")) {
		t.Errorf("board transport failure: %d %s", status, body)
	}
}

func TestAIRecipeRequiresVerifiedStartingWater(t *testing.T) {
	sample := domain.Recipe{Name: "Hazy IPA", BatchLiters: 9.4635, Efficiency: 70, SourceYeast: "Verdant IPA",
		Ingredients: []domain.Ingredient{{Name: "Pale malt", Kind: "fermentable", Amount: 2.8, Unit: "kg"}, {Name: "Citra", Kind: "hop", Use: "boil", Minutes: 10, Amount: 15, Unit: "g"}},
		Steps:       []domain.RecipeStep{{Name: "Mash", Kind: "mash", TargetC: 67, Minutes: 60}, {Name: "Boil", Kind: "boil", TargetC: 97, Minutes: 60}},
	}
	for _, tc := range []struct {
		name, model, basis, use string
		batch, boil, charge     float64
		want                    int
	}{
		{"required water missing", "", "catalog", "", 9.4635, 0, 0, 502},
		{"plausible but wrong catalogue calculation", "", "catalog", "starting keg", 9.4635, 0, 12.4, 502},
		{"shared catalogue calculation", "", "catalog", "starting keg", 9.4635, 0, 12.7, 200},
		{"Pico C oversized tap water", "pico-c", "fill-line", "", 5, 0, 8, 502},
		{"Pico C declared overfill", "pico-c", "fill-line", "starting keg", 5, 0, 8, 502},
		{"Pico C fill", "pico-c", "fill-line", "starting keg", 5, 0, 5.2, 200},
		{"pre-boil contradiction", "z", "catalog", "starting keg", 9.46, 15, 12.7, 502},
		{"fabricated measured input", "", "measured", "starting keg", 9.4635, 10.5, 13, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := sample
			draft.SourceModel, draft.BatchLiters, draft.BoilLiters = tc.model, tc.batch, tc.boil
			draft.Ingredients = append([]domain.Ingredient(nil), sample.Ingredients...)
			if tc.model == "pico-c" {
				draft.Ingredients[0].Amount = 1.5
			}
			if tc.charge > 0 {
				draft.Ingredients = append(draft.Ingredients, domain.Ingredient{Name: "Tap water", Kind: "water", Use: tc.use, Amount: tc.charge, Unit: "L"})
			}
			content, err := json.Marshal(map[string]any{"text": "Hazy", "recipe": draft, "starting_water": domain.StartingWaterBasis{Basis: tc.basis}})
			if err != nil {
				t.Fatal(err)
			}
			s, h, c := newTestServer(t)
			csrf := signIn(t, c, h.URL)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
			}))
			defer provider.Close()
			s.aiClient = ai.New()
			s.aiClient.OpenAIURL = provider.URL
			if status, p := request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, map[string]any{"provider": "openai", "model": "m", "api_key": "test-fixture", "enabled": true}, nil); status != 200 {
				t.Fatal(status, string(p))
			}
			code, b := request(t, c, "POST", h.URL+"/api/v1/ai/assist", csrf, map[string]string{"mode": "recipe", "prompt": "Draft a hazy IPA"}, nil)
			if code != tc.want {
				t.Fatalf("assist returned %d: %s", code, b)
			}
			if tc.want != 200 {
				return
			}
			var result struct {
				Recipe      domain.Recipe
				Limitations []string
			}
			if err := json.Unmarshal(b, &result); err != nil {
				t.Fatal(err)
			}
			r := result.Recipe
			if len(r.Ingredients) != 3 || r.Ingredients[2].Amount != tc.charge || r.Ingredients[2].Use != "starting keg" || r.Notes == "" || !strings.Contains(strings.Join(result.Limitations, " "), r.Notes) {
				t.Fatalf("missing validated charge or persistent notes: %s", b)
			}
			code, b = request(t, c, "POST", h.URL+"/api/v1/recipes", csrf, r, nil)
			var saved domain.Recipe
			if code != 201 || json.Unmarshal(b, &saved) != nil || saved.Notes != r.Notes {
				t.Fatalf("save returned %d: %s", code, b)
			}
			if tc.model != "" {
				return
			}
			saved.Ingredients[2].Amount = 13.1
			url := h.URL + "/api/v1/recipes/" + saved.ID
			if code, b = request(t, c, "PUT", url, csrf, saved, nil); code != 200 {
				t.Fatal(code, string(b))
			}
			code, b = request(t, c, "GET", url, csrf, nil, nil)
			if code != 200 || json.Unmarshal(b, &saved) != nil || saved.Notes != r.Notes || saved.Ingredients[2].Amount != 13.1 {
				t.Fatalf("water edit or source lost: %d %s", code, b)
			}
		})
	}
}

func TestAIWaterFromCatalogReference(t *testing.T) {
	s, _, _ := newTestServer(t)
	data, err := s.aiContext(ai.Request{Mode: "recipe", CatalogID: "public-b0b8996eb0ae446a91b89942e087c3df"})
	if err != nil {
		t.Fatal(err)
	}
	source, ok := data["recipe"].(domain.Recipe)
	if !ok {
		t.Fatal("catalog reference is missing from the AI context")
	}
	draft := source
	draft.SourceModel = ""
	draft.Ingredients = append([]domain.Ingredient(nil), source.Ingredients...)
	for i := range draft.Ingredients {
		if draft.Ingredients[i].Name == "Source starting water" {
			draft.Ingredients[i].Use = "starting keg"
		}
	}
	content, err := json.Marshal(map[string]any{"text": "Reference variation", "recipe": draft, "starting_water": domain.StartingWaterBasis{Basis: "reference"}})
	if err != nil {
		t.Fatal(err)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
	}))
	defer provider.Close()
	s.aiClient = ai.New()
	s.aiClient.OpenAIURL = provider.URL
	result, err := s.performAI(context.Background(), ai.Config{Provider: "openai", Model: "m", Enabled: true}, "fixture", ai.Request{Mode: "recipe", Prompt: "Use the reference water charge."}, data)
	if err != nil {
		t.Fatal(err)
	}
	var got domain.Recipe
	if json.Unmarshal(result.Recipe, &got) != nil || !strings.Contains(got.Notes, source.Name) {
		t.Fatal("lost catalogue water attribution")
	}
}

func TestGeminiConnectionAndRecipeValidation(t *testing.T) {
	s, h, c := newTestServer(t)
	csrf := signIn(t, c, h.URL)
	const key = "gemini-project-test-key"
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != key || r.Header.Get("Authorization") != "" {
			t.Error("request did not use the Gemini project's credential")
		}
		switch r.URL.Path {
		case "/models":
			_, _ = io.WriteString(w, `{"models":[{"name":"models/gemini-test","displayName":"Test model","supportedGenerationMethods":["generateContent"]}]}`)
		case "/models/gemini-test:generateContent":
			_, _ = io.WriteString(w, `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"text\":\"Invalid draft\",\"recipe\":{\"name\":\"Oops\",\"batch_liters\":-1}}"}]}}]}`)
		default:
			t.Errorf("unexpected model request %q", r.URL.Path)
		}
	}))
	defer provider.Close()
	s.aiClient.GeminiModelsURL = provider.URL + "/models"
	api := h.URL + "/api/v1/ai/"
	cfg := map[string]any{"provider": "gemini", "auth_mode": "api_key", "model": "gemini-test", "enabled": true, "api_key": key}
	status, body := request(t, c, "PUT", api+"settings", csrf, cfg, nil)
	if status != 200 || strings.Contains(string(body), key) {
		t.Fatalf("saving Gemini returned %d", status)
	}
	status, body = request(t, c, "GET", api+"models", csrf, nil, nil)
	if status != 200 || !strings.Contains(string(body), "gemini-test") {
		t.Fatalf("listing Gemini models: %d %s", status, body)
	}
	status, body = request(t, c, "POST", api+"assist", csrf, map[string]string{"mode": "recipe", "prompt": "Draft a recipe"}, nil)
	if status != 502 || !strings.Contains(string(body), `"code":"ai_recipe"`) || !strings.Contains(string(body), "failed brewing validation") {
		t.Fatalf("invalid Gemini recipe: %d %s", status, body)
	}
	for _, attempt := range []struct {
		method, path string
		data         any
	}{
		{"GET", "subscription?provider=gemini", nil},
		{"GET", "models?provider=gemini&auth_mode=subscription", nil},
		{"PUT", "settings", map[string]any{"provider": "gemini", "auth_mode": "subscription"}},
	} {
		status, _ = request(t, c, attempt.method, api+attempt.path, csrf, attempt.data, nil)
		if status != 400 {
			t.Errorf("%s %s status %d", attempt.method, attempt.path, status)
		}
	}
}
