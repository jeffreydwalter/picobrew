package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

func TestLocalHopSwapPreservesSourcePlan(t *testing.T) {
	s, h, c := newTestServer(t)
	csrf := signIn(t, c, h.URL)
	base := domain.Recipe{
		Name: "House ale", Style: "Pale Ale", Type: "All Grain", SourceModel: "z/zymatic",
		BatchLiters: 9.4635, Efficiency: 65, BoilLiters: 10, BoilMinutes: 60,
		SourceYeast: "US-05", Water: map[string]float64{"calcium": 50},
		Provenance:   &domain.RecipeProvenance{SourceID: "public-recipes", CatalogID: "house-ale", License: "CC BY"},
		Fermentation: []domain.FermentationStep{{Name: "Primary", TargetC: 18, Days: 9}},
		Carbonation:  domain.Carbonation{Method: "forced", Volumes: 2.4},
		Ingredients: []domain.Ingredient{
			{Name: "Pale malt", Kind: "fermentable", Unit: "kg", Amount: 1.8, Type: "Grain", Yield: 78, Color: 2},
			{Name: "Cascade", Kind: "hop", Use: "boil", Unit: "g", Amount: 15, Minutes: 60, Alpha: 6.5, Form: "Leaf"},
			{Name: "Brewing water", Kind: "water", Use: "starting keg", Unit: "L", Amount: 10},
			{Name: "Brewing water", Kind: "water", Use: "sparge", Unit: "L", Amount: 1},
		},
		Steps: []domain.RecipeStep{{Name: "Mash", Kind: "mash", TargetC: 66, Minutes: 55}, {Name: "Boil", Kind: "boil", TargetC: 95, Minutes: 60}},
	}
	status, p := request(t, c, "POST", h.URL+"/api/v1/recipes", csrf, base, nil)
	var source domain.Recipe
	if status != 201 || json.Unmarshal(p, &source) != nil {
		t.Fatalf("save source: %d %s", status, p)
	}
	const reply = `{"text":"Swap Cascade for Fuggles.","needs_water_input":false,"starting_water":{"basis":"reference","source_quote":null,"equipment_loss_l":null,"absorption_l_per_kg":null},"recipe":{"name":"House ale","style":"Pale Ale","description":"","batch_liters":9.4635,"source_model":null,"boil_liters":null,"efficiency":65,"source_yeast":"US-05","tags":[],"notes":"","ingredients":[{"name":"Fuggles","kind":"hop","use":"boil","unit":"g","amount":15,"minutes":60,"alpha":4.5},{"name":"Pale malt","kind":"fermentable","use":null,"unit":"kg","amount":1.8},{"name":"Brewing water","kind":"water","use":"starting keg","minutes":0,"unit":"L","amount":10},{"name":"Brewing water","kind":"water","use":"sparge","minutes":0,"unit":"L","amount":1}],"steps":[{"name":"Mash","kind":"mash","target_c":66,"minutes":55},{"name":"Boil","kind":"boil","target_c":95,"minutes":60}]}}`
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer model.Close()
	cfg := ai.Config{Enabled: true, Provider: ai.ProviderLocal, Model: "test", BaseURL: model.URL}
	status, p = request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, cfg, nil)
	if status != 200 {
		t.Fatalf("save settings: %d %s", status, p)
	}
	status, p = request(t, c, "POST", h.URL+"/api/v1/ai/assist", csrf, ai.Request{Mode: "recipe", RecipeID: source.ID, Prompt: "Swap Cascade for Fuggles"}, nil)
	var result ai.Result
	var draft domain.Recipe
	if status != 200 || json.Unmarshal(p, &result) != nil || json.Unmarshal(result.Recipe, &draft) != nil {
		t.Fatalf("edit: %d %s", status, p)
	}
	if draft.ID != "" || draft.Revision != 0 || draft.SourceModel != source.SourceModel || !reflect.DeepEqual(draft.Provenance, source.Provenance) {
		t.Fatalf("unexpected draft identity or attribution: %+v", draft)
	}
	if len(draft.Ingredients) != len(source.Ingredients) || !reflect.DeepEqual(draft.Ingredients[2:], source.Ingredients[2:]) {
		t.Fatalf("changed water sources or stages: %+v", draft.Ingredients)
	}
	if got := draft.Ingredients[0]; got.Name != "Fuggles" || got.Form != "" || got.Alpha != 4.5 {
		t.Fatalf("replacement hop inherited source-hop details: %+v", got)
	}
	status, p = request(t, c, "POST", h.URL+"/api/v1/recipes", csrf, draft, nil)
	var saved domain.Recipe
	if status != 201 || json.Unmarshal(p, &saved) != nil || saved.ID == source.ID || saved.ID == "" {
		t.Fatalf("save edit: %d %s", status, p)
	}
	status, p = request(t, c, "GET", h.URL+"/api/v1/recipes/"+saved.ID+"/export?format=beerxml", csrf, nil, nil)
	imported, err := recipe.Import(p, "beerxml")
	if status != 200 || err != nil {
		t.Fatalf("BeerXML round trip: %d %s (%v)", status, p, err)
	}
	got := imported[0]
	if got.BoilLiters != base.BoilLiters || got.BoilMinutes != base.BoilMinutes || got.Type != base.Type ||
		got.Ingredients[0].Name != "Pale malt" || got.Ingredients[0].Yield != 78 || got.Ingredients[0].Type != "Grain" || !reflect.DeepEqual(got.Fermentation, base.Fermentation) ||
		!reflect.DeepEqual(got.Carbonation, base.Carbonation) || !reflect.DeepEqual(got.Water, base.Water) {
		t.Fatalf("source planning details changed: %+v", got)
	}
	t.Run("selected device supplies target for the derivative", func(t *testing.T) {
		device := domain.Device{ID: "selected-z", Model: "z-series"}
		input := ai.Request{Mode: "recipe", RecipeID: source.ID, DeviceID: device.ID, Prompt: "Swap Cascade for Fuggles"}
		data := map[string]any{"device": domain.DeviceView{Device: device}, "recipe": source}
		result, err := s.performAI(t.Context(), cfg, "", input, data)
		if err != nil {
			t.Fatal(err)
		}
		var targeted domain.Recipe
		if err := json.Unmarshal(result.Recipe, &targeted); err != nil {
			t.Fatal(err)
		}
		if targeted.SourceModel != device.Model || !reflect.DeepEqual(targeted.Provenance, source.Provenance) {
			t.Fatalf("selected brewer or archive attribution changed: %+v", targeted)
		}
	})
}

func TestLocalRecipeEditRetainsOnlyApplicableBoilMeasurements(t *testing.T) {
	source := domain.Recipe{BatchLiters: 10, BoilLiters: 12, BoilMinutes: 60, Steps: []domain.RecipeStep{{Kind: "boil", Minutes: 60}}}
	for _, tc := range []struct {
		name        string
		batch       float64
		minutes     int
		boilLiters  float64
		wantLiters  float64
		wantMinutes float64
	}{
		{"resized", 5, 60, 0, 0, 60},
		{"shorter boil", 10, 30, 0, 0, 0},
		{"unchanged", 10, 60, 0, 12, 60},
		{"new pre-boil volume", 10, 60, 11.5, 11.5, 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := domain.Recipe{BatchLiters: tc.batch, BoilLiters: tc.boilLiters, Steps: []domain.RecipeStep{{Kind: "boil", Minutes: tc.minutes}}}
			restoreLocalRecipeFields(&draft, source)
			if draft.BoilLiters != tc.wantLiters || draft.BoilMinutes != tc.wantMinutes {
				t.Fatalf("stale boil metadata: %+v", draft)
			}
		})
	}
}

func TestLocalRecipeEditPreservesExplicitChanges(t *testing.T) {
	source := domain.Recipe{
		BatchLiters: 10, BoilLiters: 12, SourceModel: "z/zymatic",
		Ingredients: []domain.Ingredient{
			{Name: "Water", Kind: "water", Use: "sparge", Minutes: 30},
			{Name: "Spice", Kind: "misc", Use: "boil", Minutes: 5, SlotAddition: true},
		},
		Steps: []domain.RecipeStep{{Name: "Mash", Kind: "mash", Location: 1, DrainMinutes: 2}},
	}
	draft := domain.Recipe{
		BatchLiters: 10, BoilLiters: 11, SourceModel: "zymatic",
		Ingredients: []domain.Ingredient{
			{Name: "Water", Kind: "water", Use: "starting keg"},
			{Name: "Spice", Kind: "misc", Use: "fermenter"},
		},
		Steps: []domain.RecipeStep{{Name: "Mash", Kind: "mash"}},
	}
	restoreLocalRecipeFields(&draft, source)
	if draft.SourceModel != "zymatic" || draft.BoilLiters != 11 || draft.Steps[0].Location != 0 || draft.Steps[0].DrainMinutes != 0 {
		t.Fatalf("source model, pre-boil volume or routing overwrote requested plan: %+v", draft)
	}
	if item := draft.Ingredients[0]; item.Use != "starting keg" || item.Minutes != 0 {
		t.Fatalf("failed to keep new water stage: %+v", item)
	}
	if item := draft.Ingredients[1]; item.Use != "fermenter" || item.Minutes != 0 || item.SlotAddition {
		t.Fatalf("new spice use inherited boil timing or routing: %+v", item)
	}
}
