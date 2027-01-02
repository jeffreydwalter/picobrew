package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

func TestLocalAssistantRecipeOrClarificationAndBoard(t *testing.T) {
	f := newTapFixture(t)
	type completion struct{ mode, content string }
	replies := make(chan completion, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var reply completion
		select {
		case reply = <-replies:
		default:
			http.Error(w, "unexpected second completion", http.StatusBadRequest)
			return
		}
		var wire struct {
			Messages []struct{ Role, Content string }
			Format   json.RawMessage `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 || wire.Messages[0].Role != "system" {
			t.Errorf("invalid chat request: %+v (%v)", wire, err)
			return
		}
		if reply.mode == "board" {
			if len(wire.Format) != 0 || !strings.Contains(wire.Messages[0].Content, "guest tap board") {
				t.Error("board design used the local recipe format or the wrong instructions")
			}
		} else if len(wire.Format) == 0 || !strings.Contains(wire.Messages[0].Content, "starting_water") {
			t.Error("local recipe request lacks the water contract")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": reply.content}}}})
	}))
	t.Cleanup(provider.Close)
	f.call("PUT", "/ai/settings", map[string]any{"provider": "local", "base_url": provider.URL, "model": "fixture", "enabled": true}, 200, nil)
	ask := func(mode, prompt, content string, want int, out any) string {
		t.Helper()
		replies <- completion{mode, content}
		return f.call("POST", "/ai/assist", map[string]string{"mode": mode, "prompt": prompt}, want, out)
	}

	const measured = "Pre-boil volume: 10.5 L, grain absorption: 0.7 L/kg, equipment loss: 0.5 L."
	const draft = `{
		"text":"A pale ale.", "needs_water_input":false,
		"starting_water":{"basis":"measured","absorption_l_per_kg":0.7,"equipment_loss_l":0.5,"source_quote":"` + measured + `"},
		"recipe":{"name":"Pale Ale","style":"Pale Ale","description":"Light malt and citrus hops.","batch_liters":9.4635,"boil_liters":10.5,"source_model":null,"efficiency":70,
			"ingredients":[{"name":"Pale malt","kind":"fermentable","use":null,"amount":2,"unit":"kg"},{"name":"Cascade","kind":"hop","use":"boil","minutes":10,"amount":15,"unit":"g","alpha":5.5},{"name":"Starting keg water","kind":"water","use":"starting keg","minutes":0,"amount":12.4,"unit":"L"}],
			"source_yeast":"US-05","steps":[{"name":"Mash","kind":"mash","target_c":66,"minutes":60},{"name":"Boil","kind":"boil","target_c":97,"minutes":60}],"tags":[],"notes":""}
	}`
	var result struct{ Recipe *domain.Recipe }
	body := ask("recipe", measured, draft, 200, &result)
	if result.Recipe == nil || result.Recipe.BoilLiters != 10.5 || len(result.Recipe.Ingredients) != 3 || result.Recipe.Ingredients[2].Amount != 12.4 || !strings.Contains(result.Recipe.Notes, "0.7 L/kg") || strings.Contains(body, "source_quote") {
		t.Fatalf("lost measured charge, pre-boil volume or calculation: %s", body)
	}

	const question = "How much water do you add to the brew keg?"
	var clarification struct {
		Text   string
		Recipe *domain.Recipe
	}
	ask("recipe", "This brew uses several water additions.", `{"text":"`+question+`","needs_water_input":true,"recipe":null,"starting_water":null}`, 200, &clarification)
	if clarification.Text != question || clarification.Recipe != nil {
		t.Fatalf("unexpected clarification: %+v", clarification)
	}

	// The ingredients and provider's private answer must not reach the response or journal when the declared charge fails its calculation.
	bad := strings.Replace(strings.Replace(draft, `"amount":12.4`, `"amount":12.1`, 1), "A pale ale.", "PRIVATE_MODEL_TEXT", 1)
	body = ask("recipe", measured, bad, 502, nil)
	if !strings.Contains(body, `"code":"ai_recipe"`) || strings.Contains(body, "PRIVATE_MODEL_TEXT") {
		t.Fatalf("bad-water response: %s", body)
	}

	var board struct{ Design boardDesign }
	ask("board", "Use cards.", `{"text":"Changed to cards.","design":{"layout":"cards"}}`, 200, &board)
	if board.Design.Layout != "cards" {
		t.Fatalf("wrong board design: %+v", board)
	}

	var journal []adviceRecord
	body = f.call("GET", "/ai/advice", nil, 200, &journal)
	if len(journal) != 3 || strings.Contains(body, "PRIVATE_MODEL_TEXT") || strings.Contains(body, "source_quote") {
		t.Fatalf("unexpected journal: %s", body)
	}
	var valid, clarified, rejected bool
	for _, entry := range journal {
		if entry.Mode != "recipe" {
			t.Fatalf("board design saved as brew advice: %+v", entry)
		}
		switch entry.Status {
		case "error":
			rejected = len(entry.Recipe) == 0 && entry.Error != "" && entry.Text == ""
		case "complete":
			valid = valid || len(entry.Recipe) > 0 && entry.Text == "A pale ale."
			clarified = clarified || len(entry.Recipe) == 0 && entry.Text == question
		}
	}
	if !valid || !clarified || !rejected {
		t.Fatalf("missing completed draft, clarification, or safe failure: %s", body)
	}
}
