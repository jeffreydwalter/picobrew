package catalog

import (
	"math"
	"slices"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

// The estimate for generated recipes should stay close to the starting water
// that real recipes state.
func TestStartingWaterEstimateMatchesCatalogRecipes(t *testing.T) {
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	var misses []float64
	short, replaced := 0, 0
	for _, entry := range a.entries {
		d, err := a.Detail(entry.ID)
		if err != nil || d.Recipe == nil || d.Recipe.BatchLiters <= 5 {
			continue
		}
		r := *d.Recipe
		stated := slices.IndexFunc(r.Ingredients, func(in domain.Ingredient) bool { return in.Name == "Source starting water" })
		grain := slices.ContainsFunc(r.Ingredients, func(in domain.Ingredient) bool { return in.Kind == "fermentable" })
		if stated < 0 || !grain {
			continue
		}
		if _, note := recipe.FillStartingWater(r, ""); note != "" {
			replaced++
		}
		want := r.Ingredients[stated].Amount
		r.Ingredients = slices.DeleteFunc(slices.Clone(r.Ingredients), func(in domain.Ingredient) bool { return in.Kind == "water" })
		filled, _ := recipe.FillStartingWater(r, "")
		miss := want - filled.Ingredients[len(filled.Ingredients)-1].Amount
		if miss > 1 {
			short++
		}
		misses = append(misses, math.Abs(miss))
	}
	slices.Sort(misses)
	if len(misses) < 1000 {
		t.Fatalf("compared only %d recipes", len(misses))
	}
	median, worst := misses[len(misses)/2], misses[len(misses)-1]
	t.Logf("%d recipes: median miss %.2f L, worst %.2f L, more than 1 L short %d, stated water replaced %d", len(misses), median, worst, short, replaced)
	if median > 0.5 || worst > 2.5 || short > len(misses)/100 || replaced > 0 {
		t.Error("the estimate no longer matches the catalog")
	}
}
