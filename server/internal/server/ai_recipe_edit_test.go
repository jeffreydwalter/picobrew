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
	_, h, c := newTestServer(t)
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
		},
		Steps: []domain.RecipeStep{{Name: "Mash", Kind: "mash", TargetC: 66, Minutes: 55}, {Name: "Boil", Kind: "boil", TargetC: 95, Minutes: 60}},
	}
	status, p := request(t, c, "POST", h.URL+"/api/v1/recipes", csrf, base, nil)
	var source domain.Recipe
	if status != 201 || json.Unmarshal(p, &source) != nil {
		t.Fatalf("save source: %d %s", status, p)
	}
	const reply = `{"text":"Swap Cascade for Fuggles.","recipe":{"name":"House ale","style":"Pale Ale","description":"","batch_liters":9.4635,"efficiency":65,"source_yeast":"US-05","tags":[],"notes":"","ingredients":[{"name":"Fuggles","kind":"hop","use":"boil","unit":"g","amount":15,"minutes":60,"alpha":4.5},{"name":"Pale malt","kind":"fermentable","unit":"kg","amount":1.8},{"name":"Brewing water","kind":"water","use":"starting keg","unit":"L","amount":10}],"steps":[{"name":"Mash","kind":"mash","target_c":66,"minutes":55},{"name":"Boil","kind":"boil","target_c":95,"minutes":60}]}}`
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer model.Close()
	status, p = request(t, c, "PUT", h.URL+"/api/v1/ai/settings", csrf, ai.Config{Enabled: true, Provider: ai.ProviderLocal, Model: "test", BaseURL: model.URL}, nil)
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
}

func TestLocalRecipeEditDropsStaleBoilMeasurements(t *testing.T) {
	source := domain.Recipe{BatchLiters: 10, BoilLiters: 12, BoilMinutes: 60, Steps: []domain.RecipeStep{{Kind: "boil", Minutes: 60}}}
	for _, tc := range []struct {
		name        string
		batch       float64
		minutes     int
		wantMinutes float64
	}{{"resized", 5, 60, 60}, {"shorter boil", 10, 30, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			draft := domain.Recipe{BatchLiters: tc.batch, Steps: []domain.RecipeStep{{Kind: "boil", Minutes: tc.minutes}}}
			restoreLocalRecipeFields(&draft, source)
			if draft.BoilLiters != 0 || draft.BoilMinutes != tc.wantMinutes {
				t.Fatalf("stale boil metadata: %+v", draft)
			}
		})
	}
}
