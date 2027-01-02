package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

func TestProviderRequestsAndStructuredDraft(t *testing.T) {
	for _, provider := range []string{"openai", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("invalid request headers")
				}
				if provider == "openai" && r.Header.Get("Authorization") != "Bearer test-private-key" {
					t.Error("missing OpenAI auth")
				}
				if provider == "anthropic" && (r.Header.Get("x-api-key") != "test-private-key" || r.Header.Get("anthropic-version") == "") {
					t.Error("missing Anthropic auth/version")
				}
				var body struct {
					Model    string
					System   string
					Messages []struct{ Role, Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body.Model != "selected-model" {
					t.Error("model changed")
				}
				if provider == "openai" {
					if len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[0].Content != systemPrompt {
						t.Error("OpenAI request is missing the shared system prompt")
					}
				} else if body.System != systemPrompt {
					t.Error("Anthropic request is missing the shared system prompt")
				}
				draft := `{"text":"Draft for review","starting_water":{"basis":"fill-line"},"recipe":{"name":"Test ale","source_model":"pico-c","batch_liters":5,"ingredients":[{"name":"Starting keg water","kind":"water","unit":"L","amount":5.2,"use":"starting keg","minutes":0}]}}`
				w.Header().Set("Content-Type", "application/json")
				if provider == "openai" {
					_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "```json\n" + draft + "\n```"}}}})
				} else {
					_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]string{"type": "text", "text": draft}}})
				}
			}))
			defer srv.Close()
			c := New()
			c.HTTP = srv.Client()
			c.OpenAIURL = srv.URL
			c.AnthropicURL = srv.URL
			out, err := c.Assist(context.Background(), Config{Provider: provider, Model: "selected-model", Enabled: true}, "test-private-key", Request{Mode: "recipe", Prompt: "Build a pale ale"}, map[string]any{"temperature": 65})
			if err != nil {
				t.Fatal(err)
			}
			if out.Text != "Draft for review" || !json.Valid(out.Recipe) || out.StartingWater.Basis != "fill-line" || len(out.Limitations) == 0 {
				t.Fatalf("bad structured response: %+v", out)
			}
		})
	}
}

func TestRecipePromptStartingWaterExamples(t *testing.T) {
	seen := map[string]bool{}
	for line := range strings.SplitSeq(systemPrompt, "\n") {
		if !strings.HasPrefix(line, `{"starting_water":`) {
			continue
		}
		result, err := parseResult(line, "recipe", apiBillingNotice)
		if err != nil {
			t.Fatal(err)
		}
		var r domain.Recipe
		if err := json.Unmarshal(result.Recipe, &r); err != nil {
			t.Fatal(err)
		}
		water := result.StartingWater
		seen[water.Basis] = true
		var want float64
		switch water.Basis {
		case "catalog":
			want = math.Round(10*(r.BatchLiters+1.0+2.8*0.8)) / 10
		case "measured":
			if water.SourceQuote != "Pre-boil volume is 10.5 L, grain absorption is 0.7 L/kg, and equipment loss is 0.5 L" || water.AbsorptionLPerKG == nil || water.EquipmentLossL == nil {
				t.Fatalf("measured inputs or their source missing: %+v", water)
			}
			absorption := *water.AbsorptionLPerKG
			want = r.BoilLiters + 2*absorption + *water.EquipmentLossL
		default:
			t.Fatalf("unexpected example basis %q", water.Basis)
		}
		if len(r.Ingredients) != 1 {
			t.Fatal("expected a single starting charge in the worked example")
		}
		row := r.Ingredients[0]
		if !strings.Contains(result.Text, fmt.Sprintf("%g L", row.Amount)) {
			t.Errorf("%s preview text is missing the recipe's starting charge in liters", water.Basis)
		}
		if row.Kind != "water" || row.Unit != "L" || row.Use != "starting keg" || row.Minutes != 0 || math.Abs(row.Amount-want) > 1e-9 {
			t.Fatalf("incorrect %s charge in example: %+v, want %.2f L", water.Basis, row, want)
		}
	}
	if !seen["catalog"] || !seen["measured"] {
		t.Fatal("expected catalog and measured examples")
	}
	for _, required := range []string{`"reference"`, `"supplied"`, `"fill-line"`, "sparge", "top-up", "reservoir", "recipe.notes", "5.20 L", `"needs_water_input":true`} {
		if !strings.Contains(systemPrompt, required) {
			t.Errorf("missing recipe water guidance for %q", required)
		}
	}
}

func TestParseResultRequiresExplicitWaterQuestion(t *testing.T) {
	const question = "What starting charge did you measure for the brew keg?"
	out, err := parseResult(`{"needs_water_input":true,"text":"`+question+`"}`, "recipe", apiBillingNotice)
	if err != nil || out.Text != question || len(out.Recipe) != 0 {
		t.Fatalf("unexpected clarification: %+v %v", out, err)
	}
	for _, malformed := range []string{
		`{"text":"Draft is ready"}`,
		`{"needs_water_input":true,"text":" "}`,
		`{"needs_water_input":true,"text":"What water?","recipe":{"name":"Incomplete"}}`,
	} {
		if _, err := parseResult(malformed, "recipe", apiBillingNotice); err == nil {
			t.Errorf("accepted invalid water clarification: %s", malformed)
		}
	}
}

func TestProviderFailuresDoNotExposeBodyOrRetry(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(401)
		_, _ = w.Write([]byte("private key and confidential provider error"))
	}))
	defer srv.Close()
	c := New()
	c.OpenAIURL = srv.URL
	_, err := c.Assist(context.Background(), Config{Provider: "openai", Model: "m", Enabled: true}, "private-key", Request{Mode: "live"}, nil)
	if err == nil || strings.Contains(err.Error(), "confidential") || strings.Contains(err.Error(), "private-key") || calls != 1 {
		t.Fatalf("unsafe failure: %v; calls=%d", err, calls)
	}
}

func TestProviderRedirectDoesNotForwardKey(t *testing.T) {
	leaked := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	c := New()
	c.OpenAIURL = origin.URL
	_, err := c.Assist(context.Background(), Config{Provider: "openai", Model: "m", Enabled: true}, "key", Request{Mode: "live"}, nil)
	if err == nil || leaked {
		t.Fatalf("redirect accepted or credentials forwarded: %v", err)
	}
}

func TestDisabledAndOversizedRequestsNeverCallProvider(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer srv.Close()
	c := New()
	c.OpenAIURL = srv.URL
	cases := []struct {
		cfg   Config
		input Request
	}{{Config{Provider: "openai", Model: "m"}, Request{}}, {Config{Provider: "openai", Model: "m", Enabled: true}, Request{Prompt: strings.Repeat("x", 16001)}}}
	for _, v := range cases {
		if _, err := c.Assist(context.Background(), v.cfg, "key", v.input, nil); err == nil {
			t.Error("invalid request accepted")
		}
	}
	if calls != 0 {
		t.Fatalf("made %d calls", calls)
	}
}
