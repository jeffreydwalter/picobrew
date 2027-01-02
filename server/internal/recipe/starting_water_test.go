package recipe_test

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

func TestFillStartingWater(t *testing.T) {
	water := func(name, use string, liters float64) domain.Ingredient {
		return domain.Ingredient{Name: name, Kind: "water", Unit: "L", Use: use, Amount: liters}
	}
	for _, test := range []struct {
		name, model string
		batch       float64
		water       []domain.Ingredient
		want        float64
		lines       int
		note        string
	}{
		{"missing", "", 10, nil, 12.6, 1, "is an estimate"},
		{"missing for a Z", "z-series", 10, nil, 12.6, 1, "is an estimate"},
		{"too little", "", 10, []domain.Ingredient{water("Tap water", "", 10)}, 12.6, 1, "Tap water (10 L) was too little for this batch and was replaced with 12.6 L."},
		{"enough but unassigned", "", 10, []domain.Ingredient{water("Water", "", 13)}, 13, 1, ""},
		{"catalog water", "", 10, []domain.Ingredient{water("Source starting water", "mash", 12)}, 12, 1, ""},
		{"separate lines", "", 10, []domain.Ingredient{water("Mash water", "", 8), water("Sparge water", "", 5)}, 8, 2, "may be too little"},
		{"sparge only", "", 10, []domain.Ingredient{water("Sparge water", "sparge", 25)}, 25, 1, "may be too little"},
		{"sparge by name", "", 10, []domain.Ingredient{water("Sparge water", "", 13)}, 13, 1, "may be too little"},
		{"far too much", "", 10, []domain.Ingredient{water("Water", "", 13000)}, 13000, 1, "13000 L is much more"},
		{"far too much in the keg", "", 10, []domain.Ingredient{water("Water", "starting keg", 30)}, 30, 1, "30 L is much more"},
		{"small batch", "", 5, nil, 0, 0, "not estimated"},
		{"small batch with its fill", "", 5, []domain.Ingredient{water("Water", "", 5.2)}, 5.2, 1, ""},
		{"tiny batch at the Pico fill line", "pico-c", 2, []domain.Ingredient{water("Water", "starting keg", 5.2)}, 5.2, 1, ""},
		{"small batch with too little", "", 5, []domain.Ingredient{water("Water", "", 3)}, 0, 0, "Water (3 L) was too little for this batch and was removed."},
		{"larger batch for a Pico", "pico-c", 10, nil, 0, 0, "not estimated"},
	} {
		r := source()
		r.BatchLiters = test.batch
		r.Ingredients = append(r.Ingredients, test.water...)
		before := len(r.Ingredients)
		got, note := recipe.FillStartingWater(r, test.model)
		var lines []domain.Ingredient
		for _, in := range got.Ingredients {
			if in.Kind == "water" {
				lines = append(lines, in)
			}
		}
		if len(lines) != test.lines || len(lines) > 0 && math.Abs(lines[0].Amount-test.want) > 1e-9 || (note == "") != (test.note == "") || !strings.Contains(note, test.note) {
			t.Errorf("%s: water = %+v; note = %q", test.name, lines, note)
		}
		if settled := note == "" || strings.Contains(note, "estimate."); test.lines == 1 && settled && lines[0].Use != "starting keg" && test.name != "catalog water" {
			t.Errorf("%s: the Hub will not recognize %+v", test.name, lines[0])
		}
		if len(r.Ingredients) != before || len(test.water) > 0 && r.Ingredients[before-1] != test.water[len(test.water)-1] {
			t.Errorf("%s: changed the original recipe", test.name)
		}
		if again, _ := recipe.FillStartingWater(got, test.model); !reflect.DeepEqual(again, got) {
			t.Errorf("%s: a second pass changed the recipe: %+v", test.name, again.Ingredients)
		}
	}
}

// Sugar and extract dissolve in the wort, so they don't hold back water.
func TestFillStartingWaterIgnoresKettleSugar(t *testing.T) {
	r := source()
	r.Ingredients = append(r.Ingredients, domain.Ingredient{Name: "Candi sugar", Kind: "fermentable", Type: "Sugar", Unit: "kg", Amount: 5})
	got, _ := recipe.FillStartingWater(r, "")
	if water := got.Ingredients[len(got.Ingredients)-1]; water.Amount != 12.6 {
		t.Fatalf("water = %+v", water)
	}
}
