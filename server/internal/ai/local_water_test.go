package ai

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

const localMeasuredDraft = `{
	"text":"The starting charge is 11.9 L.",
	"needs_water_input":false,
	"starting_water":{"basis":"measured","absorption_l_per_kg":0.7,"equipment_loss_l":0,
		"source_quote":"Pre-boil volume is 10.5 L, absorption is 0.7 L/kg and measured equipment loss is 0 L."},
	"recipe":{"name":"Pale ale","style":"Pale ale","description":"A light pale ale.","batch_liters":9.46,
		"boil_liters":10.5,"source_model":null,"efficiency":70,
		"ingredients":[{"name":"Pale malt","kind":"fermentable","amount":2,"unit":"kg","use":"mash"},
			{"name":"Starting keg water","kind":"water","use":"starting keg","minutes":0,"amount":11.9,"unit":"L"},
			{"name":"Reservoir fill","kind":"water","use":"reservoir","minutes":0,"amount":1,"unit":"L"},
			{"name":"Cascade","kind":"hop","use":"boil","minutes":20,"amount":10,"unit":"g","alpha":5.5}],
		"source_yeast":"US-05","steps":[{"name":"Mash","kind":"mash","target_c":66,"minutes":45},
			{"name":"Boil","kind":"boil","target_c":100,"minutes":60}],"tags":[],"notes":"Measured keg charge."}
}`

func TestLocalRecipeWaterResponses(t *testing.T) {
	const question = "How many liters go in the brew keg?"
	const clarification = `{"text":"How many liters go in the brew keg?","needs_water_input":true,"recipe":null,"starting_water":null}`
	for _, tc := range []struct {
		name, answer, wantText string
	}{
		{"complete", localMeasuredDraft, "The starting charge is 11.9 L."},
		{"wrapped clarification", "Before I draft the recipe:\n" + clarification + "\nThank you.", question},
		{"empty answer", `{"text":"","needs_water_input":false,"recipe":null,"starting_water":null}`, ""},
		{"clarification with recipe", `{"text":"How much?","needs_water_input":true,"recipe":{},"starting_water":null}`, ""},
		{"clarification with evidence", `{"text":"How much?","needs_water_input":true,"recipe":null,"starting_water":{"basis":"measured"}}`, ""},
		{"recipe array", `{"text":"Draft","needs_water_input":false,"recipe":[],"starting_water":{"basis":"catalog"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request struct {
				Format struct {
					Type       string `json:"type"`
					Definition struct {
						Strict bool             `json:"strict"`
						Schema waterSchemaField `json:"schema"`
					} `json:"json_schema"`
				} `json:"response_format"`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if tc.name == "complete" {
					if request.Format.Type != "json_schema" || !request.Format.Definition.Strict {
						t.Error("local recipe request did not ask for strict JSON Schema output")
					}
					testWaterResponseSchema(t, request.Format.Definition.Schema)
				}
				reply := map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": tc.answer}}}}
				if err := json.NewEncoder(w).Encode(reply); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			cfg := Config{Provider: ProviderLocal, Model: "fixture", Enabled: true, BaseURL: server.URL}
			input := Request{Mode: "recipe", Prompt: "Pre-boil volume is 10.5 L, absorption is 0.7 L/kg and measured equipment loss is 0 L."}
			out, err := New().Assist(t.Context(), cfg, "", input, nil)
			if tc.wantText == "" {
				if !errors.Is(err, ErrNoRecipe) {
					t.Errorf("got %v, want ErrNoRecipe", err)
				}
				return
			}
			if err != nil || out.Text != tc.wantText {
				t.Fatalf("got %q, %v; want %q", out.Text, err, tc.wantText)
			}
			if tc.name == "complete" {
				proof := out.StartingWater
				if proof.Basis != "measured" || proof.SourceQuote != input.Prompt || proof.AbsorptionLPerKG == nil || *proof.AbsorptionLPerKG != 0.7 || proof.EquipmentLossL == nil || *proof.EquipmentLossL != 0 {
					t.Errorf("water evidence changed in transit: %+v", proof)
				}
				var recipe struct {
					BoilLiters  float64 `json:"boil_liters"`
					Ingredients []struct{ Use string }
				}
				if err := json.Unmarshal(out.Recipe, &recipe); err != nil || recipe.BoilLiters != 10.5 || len(recipe.Ingredients) != 4 || recipe.Ingredients[2].Use != "reservoir" {
					t.Errorf("recipe lost pre-boil volume or separate water stage: %s", out.Recipe)
				}
			} else if len(out.Recipe) != 0 || out.StartingWater.Basis != "" {
				t.Errorf("clarification carried an unexpected draft or basis: %+v", out)
			}
		})
	}
}

// Inspect the schema that actually reached the local server. A fixture that only
// returns a canned reply can pass even when constrained decoding forbids the reply.
type waterSchemaField struct {
	Type       any
	Enum       []string
	Properties map[string]waterSchemaField
	Items      *waterSchemaField
	AnyOf      []waterSchemaField
	Minimum    float64
}

func testWaterResponseSchema(t *testing.T, schema waterSchemaField) {
	t.Helper()
	allows := func(field waterSchemaField, typ string) bool {
		if types, ok := field.Type.([]any); ok {
			return slices.Contains(types, any(typ))
		}
		return field.Type == typ
	}
	recipe := schema.Properties["recipe"]
	proof := schema.Properties["starting_water"]
	if schema.Type != "object" || len(schema.AnyOf) > 0 || !allows(schema.Properties["needs_water_input"], "boolean") {
		t.Error("the water response must have a strict object root and a boolean clarification flag")
	}
	for _, tc := range []struct {
		name, typ string
		field     waterSchemaField
	}{
		{"recipe", "object", recipe}, {"starting_water", "object", proof},
		{"boil_liters", "number", recipe.Properties["boil_liters"]}, {"source_model", "string", recipe.Properties["source_model"]},
		{"absorption_l_per_kg", "number", proof.Properties["absorption_l_per_kg"]},
		{"equipment_loss_l", "number", proof.Properties["equipment_loss_l"]}, {"source_quote", "string", proof.Properties["source_quote"]},
	} {
		if !allows(tc.field, tc.typ) || !allows(tc.field, "null") {
			t.Errorf("%s must allow %s and null: %v", tc.name, tc.typ, tc.field.Type)
		}
	}
	for _, basis := range []string{"supplied", "measured", "catalog", "reference", "fill-line"} {
		if !slices.Contains(proof.Properties["basis"].Enum, basis) {
			t.Errorf("schema excludes the %s basis", basis)
		}
	}
	items := recipe.Properties["ingredients"].Items
	if items == nil {
		t.Error("schema excludes ingredients")
		return
	}
	for _, variant := range items.AnyOf {
		if !slices.Contains(variant.Properties["kind"].Enum, "water") {
			continue
		}
		use := variant.Properties["use"]
		minutes := variant.Properties["minutes"]
		if !allows(use, "string") || (len(use.Enum) != 0 && !slices.Contains(use.Enum, "reservoir")) || !allows(minutes, "integer") || minutes.Minimum > 0 {
			t.Error("schema excludes a separate reservoir fill at minute zero")
		}
		return
	}
	t.Error("schema excludes water ingredients")
}
