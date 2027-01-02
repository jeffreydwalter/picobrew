package catalog

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

// These brew sheets specify mash and steeping loads. Include only the solids
// charged at those stages. Soluble sugars and extracts do not absorb brewing water.
func catalogMashSolidsKG(r domain.Recipe) float64 {
	var kilograms float64
	for _, in := range r.Ingredients {
		switch in.Type {
		case "Sugar", "Extract", "Dry Extract", "Liquid Extract":
			continue
		}
		switch {
		case in.Unit == "kg" && (in.Use == "mash" || in.Use == "steep"):
			kilograms += in.Amount
		case in.Unit == "g" && in.Use == "mash":
			kilograms += in.Amount / 1000
		}
	}
	return kilograms
}

// The archive records recipe instructions, not brewed yields. Check a
// reference-based reply and an estimated reply against each of its stated fills.
func TestStartingWaterEstimateMatchesCatalogRecipes(t *testing.T) {
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}

	const stockFillLiters = 4.27 * 3.785411784
	var misses []float64
	var overCapacity, withoutGrain, short int
	for _, entry := range a.entries {
		d, err := a.Detail(entry.ID)
		if err != nil {
			t.Fatalf("%s: %v", entry.ID, err)
		}
		if d.Recipe == nil || d.Recipe.BatchLiters <= 5 {
			continue
		}
		r := *d.Recipe
		stated := slices.IndexFunc(r.Ingredients, func(in domain.Ingredient) bool { return in.Name == "Source starting water" })
		hasFermentables := slices.ContainsFunc(r.Ingredients, func(in domain.Ingredient) bool { return in.Kind == "fermentable" })
		if stated < 0 || !hasFermentables {
			continue
		}
		if d.SourceModel != "z/zymatic" || d.SourceID != "public-recipes" {
			t.Fatalf("%s: unexpected equipment or source for the calibration sample", entry.ID)
		}
		want := r.Ingredients[stated].Amount
		if want <= stockFillLiters {
			if _, err := recipe.ValidateGeneratedWater(r, "z", domain.StartingWaterBasis{Basis: "reference"}, d.Recipe); err != nil {
				t.Fatalf("%s: rejected the recorded reference charge of %.3f L: %v", entry.ID, want, err)
			}
		}

		// Simulate a provider following the prompt's calculation, independently
		// of the water validator. A recipe without solid grain still needs a
		// different source for its starting charge.
		grainKG := catalogMashSolidsKG(r)
		provided := math.Round((r.BatchLiters+1+0.8*grainKG)*10) / 10
		r.Ingredients = slices.DeleteFunc(slices.Clone(r.Ingredients), func(in domain.Ingredient) bool { return in.Kind == "water" })
		r.Ingredients = append(r.Ingredients, domain.Ingredient{Name: "Starting keg water", Kind: "water", Use: "starting keg", Unit: "L", Amount: provided})
		_, err = recipe.ValidateGeneratedWater(r, "z", domain.StartingWaterBasis{Basis: "catalog"}, nil)
		if grainKG == 0 {
			if err == nil || !strings.Contains(err.Error(), "measured grain bill") {
				t.Fatalf("%s: accepted catalogue basis without solid grain or gave the wrong reason: %v", entry.ID, err)
			}
			withoutGrain++
			continue
		}
		if provided > stockFillLiters {
			if err == nil || !strings.Contains(err.Error(), "working fill") {
				t.Fatalf("%s: provider charge %.1f L exceeds the stock working fill; got %v", entry.ID, provided, err)
			}
			overCapacity++
			continue
		}
		if err != nil {
			t.Fatalf("%s: rejected the feasible provider charge %.1f L: %v", entry.ID, provided, err)
		}
		miss := want - provided
		if miss > 1 {
			short++
		}
		misses = append(misses, math.Abs(miss))
	}

	if len(misses) != 1222 || overCapacity != 77 || withoutGrain != 8 {
		t.Fatalf("accepted %d catalogue estimates, rejected %d over capacity and %d without solid grain", len(misses), overCapacity, withoutGrain)
	}
	slices.Sort(misses)
	median, worst := misses[len(misses)/2], misses[len(misses)-1]
	t.Logf("%d feasible provider estimates: median miss %.2f L, worst %.2f L, more than 1 L short %d; rejected %d over capacity and %d without solid grain", len(misses), median, worst, short, overCapacity, withoutGrain)
	if median > 0.42 || worst > 3.29 || short > 34 {
		t.Error("catalogue estimates diverged from the archived charges")
	}
}
