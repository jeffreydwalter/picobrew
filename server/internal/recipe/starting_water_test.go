package recipe_test

import (
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

func TestValidateStartingWater(t *testing.T) {
	water := func(use string, liters float64) domain.Ingredient {
		return domain.Ingredient{Name: use + " water", Kind: "water", Unit: "L", Use: use, Amount: liters}
	}
	for _, tc := range []struct {
		name, model string
		batch, boil float64
		rows        []domain.Ingredient
		wantErr     string
	}{
		{"explicit exceeds Pico C fill", "pico-c", 5, 0, []domain.Ingredient{water("starting keg", 8)}, "5.20 L working fill"},
		{"mixed charge exceeds Pico C fill", "pico-c", 5, 0, []domain.Ingredient{water("starting keg", 3), water("starting keg", 3)}, "5.20 L working fill"},
		{"enough water in staged charge", "z", 10, 15, []domain.Ingredient{water("starting keg", 10), water("sparge", 5)}, ""},
		{"post-boil water cannot satisfy pre-boil", "z", 10, 15, []domain.Ingredient{water("starting keg", 10), water("post-boil", 5)}, "15.00 L pre-boil"},
		{"reservoir water cannot top up the batch", "pico-c", 5, 0, []domain.Ingredient{water("starting keg", 4), water("reservoir", 2)}, "5.00 L finished batch"},
		{"top-up may supply finished batch", "z", 10, 8, []domain.Ingredient{water("starting keg", 8), water("fermenter", 2)}, ""},
		{"explicit keg cannot make boil", "z", 10, 15, []domain.Ingredient{water("starting keg", 12.6)}, "15.00 L pre-boil"},
		{"unknown water is not silently reassigned", "pico-c", 5, 0, []domain.Ingredient{water("", 8)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := source()
			r.BatchLiters, r.BoilLiters, r.Ingredients = tc.batch, tc.boil, tc.rows
			err := recipe.ValidateStartingWater(r, tc.model)
			if (err != nil) != (tc.wantErr != "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidateGeneratedWater(t *testing.T) {
	number := func(v float64) *float64 { return &v }
	charge := func(use string, liters float64) domain.Ingredient {
		return domain.Ingredient{Name: "Tap water", Kind: "water", Unit: "L", Use: use, Amount: liters}
	}
	ref := source()
	ref.Ingredients = append(ref.Ingredients, charge("starting keg", 12.3))
	catalog := domain.StartingWaterBasis{Basis: "catalog"}
	measured := domain.StartingWaterBasis{Basis: "measured", AbsorptionLPerKG: number(0.7), EquipmentLossL: number(0.4)}
	fromRef := domain.StartingWaterBasis{Basis: "reference"}
	pico := domain.StartingWaterBasis{Basis: "fill-line"}

	for _, tc := range []struct {
		name, model       string
		batch, boil       float64
		water             []domain.Ingredient
		basis             domain.StartingWaterBasis
		ref               *domain.Recipe
		wantNote, wantErr string
	}{
		{"missing water", "", 10, 0, nil, catalog, nil, "", "starting keg"},
		{"no basis", "z", 10, 0, []domain.Ingredient{charge("starting keg", 12.6)}, domain.StartingWaterBasis{}, nil, "", "basis"},
		{"unassigned Pico water", "pico-c", 5, 0, []domain.Ingredient{charge("", 8)}, pico, nil, "", "starting keg"},
		{"Pico C over fill", "pico-c", 5, 0, []domain.Ingredient{charge("starting keg", 8)}, pico, nil, "", "5.20 L working fill"},
		{"Pico C fill", "pico-c", 5, 0, []domain.Ingredient{charge("starting keg", 5.2)}, pico, nil, "marked pico-c", ""},
		{"Pico Pro fill", "pico-pro", 5, 0, []domain.Ingredient{charge("starting keg", 5.2)}, pico, nil, "marked pico-pro", ""},
		{"Pico S speculative low fill", "pico-s", 4, 0, []domain.Ingredient{charge("starting keg", 4.5)}, pico, nil, "", "marked pico-s"},
		{"Pico with catalogue value", "pico-s", 4, 0, []domain.Ingredient{charge("starting keg", 5.2)}, catalog, nil, "", "cannot supply"},
		{"shared stock", "", 10, 0, []domain.Ingredient{charge("starting keg", 12.6)}, catalog, nil, "0.8 L/kg", ""},
		{"Z device", "z-series", 10, 0, []domain.Ingredient{charge("starting keg", 12.6)}, catalog, nil, "1 L loss allowance", ""},
		{"Zymatic split measured charge", "zymatic", 10, 0, []domain.Ingredient{charge("starting keg", 6.1), charge("starting keg", 6.5)}, catalog, nil, "12.6 L", ""},
		{"catalogue miscalculation", "z", 10, 0, []domain.Ingredient{charge("starting keg", 12)}, catalog, nil, "", "12.6 L"},
		{"catalogue with explicit pre-boil", "z", 10, 12, []domain.Ingredient{charge("starting keg", 13.6)}, catalog, nil, "12 L declared pre-boil", ""},
		{"catalogue retains combined loss for low pre-boil", "z", 10, 10.5, []domain.Ingredient{charge("starting keg", 12.6)}, catalog, nil, "1 L loss allowance", ""},
		{"catalogue cannot ignore 15 L explicit pre-boil", "z", 10, 15, []domain.Ingredient{charge("starting keg", 12.6)}, catalog, nil, "", "15.00 L pre-boil"},
		{"catalogue over stock fill on a shared draft", "", 10, 15, []domain.Ingredient{charge("starting keg", 16.6)}, catalog, nil, "", "16.16 L"},
		{"catalogue below sample range", "z", 5, 0, []domain.Ingredient{charge("starting keg", 7.6)}, catalog, nil, "", "1.45–4.20"},
		{"catalogue with separate sparge", "z", 10, 0, []domain.Ingredient{charge("starting keg", 12.6), charge("sparge", 3)}, catalog, nil, "", "staged additions"},
		{"measured", "z", 10, 12, []domain.Ingredient{charge("starting keg", 13.8)}, measured, nil, "0.7 L/kg measured absorption", ""},
		{"measured zero equipment loss", "z", 10, 12, []domain.Ingredient{charge("starting keg", 13.4)}, domain.StartingWaterBasis{Basis: "measured", AbsorptionLPerKG: number(0.7), EquipmentLossL: number(0)}, nil, "0 L measured equipment loss", ""},
		{"measured missing boil", "z", 10, 0, []domain.Ingredient{charge("starting keg", 13.8)}, measured, nil, "", "requires pre-boil"},
		{"measured missing equipment loss", "z", 10, 12, []domain.Ingredient{charge("starting keg", 13.8)}, domain.StartingWaterBasis{Basis: "measured", AbsorptionLPerKG: number(0.7)}, nil, "", "requires pre-boil"},
		{"measured rounded to nearest centiliter", "z", 10, 12.003, []domain.Ingredient{charge("starting keg", 13.8)}, measured, nil, "12.003 L pre-boil", ""},
		{"measured rounded below stated boil with zero losses", "z", 10, 12.003, []domain.Ingredient{charge("starting keg", 12)}, domain.StartingWaterBasis{Basis: "measured", AbsorptionLPerKG: number(0), EquipmentLossL: number(0)}, nil, "12.003 L pre-boil", ""},
		{"measured rounded the wrong way", "z", 10, 12.003, []domain.Ingredient{charge("starting keg", 13.81)}, measured, nil, "", "13.803 L"},
		{"measured wrong round", "z", 10, 12, []domain.Ingredient{charge("starting keg", 14)}, measured, nil, "", "13.800 L"},
		{"reference charge", "z", 10, 0, []domain.Ingredient{charge("starting keg", 12.3)}, fromRef, &ref, "House Ale", ""},
		{"missing reference", "z", 10, 0, []domain.Ingredient{charge("starting keg", 12.3)}, fromRef, nil, "", "reference"},
		{"changed reference charge", "z", 10, 0, []domain.Ingredient{charge("starting keg", 12.6)}, fromRef, &ref, "", "preserve"},
		{"changed reference volume", "z", 9, 0, []domain.Ingredient{charge("starting keg", 12.3)}, fromRef, &ref, "", "preserve"},
		{"overwrite known reference with catalogue", "z", 10, 0, []domain.Ingredient{charge("starting keg", 12.6)}, catalog, &ref, "", "reference states starting water"},
		{"supplied charge with separate top-up", "z", 10, 8, []domain.Ingredient{charge("starting keg", 9), charge("fermenter", 1)}, domain.StartingWaterBasis{Basis: "supplied"}, nil, "supplied by the brewer", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := source()
			r.BatchLiters, r.BoilLiters = tc.batch, tc.boil
			r.Ingredients = append(r.Ingredients, tc.water...)
			note, err := recipe.ValidateGeneratedWater(r, tc.model, tc.basis, tc.ref)
			if (err != nil) != (tc.wantErr != "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(note, tc.wantNote) {
				t.Fatalf("note = %q, error = %v", note, err)
			}
		})
	}
}

func TestGeneratedWaterKeepsSourceStages(t *testing.T) {
	original := source()
	original.Ingredients = append(original.Ingredients, domain.Ingredient{Name: "RO water", Kind: "water", Unit: "L", Amount: 8, Use: "starting keg"},
		domain.Ingredient{Name: "Well water", Kind: "water", Unit: "L", Amount: 4, Use: "starting keg"},
		domain.Ingredient{Name: "Sparge water", Kind: "water", Unit: "L", Amount: 1, Use: "sparge"})
	basis := domain.StartingWaterBasis{Basis: "reference"}
	if _, err := recipe.ValidateGeneratedWater(original, "z", basis, &original); err != nil {
		t.Fatal(err)
	}
	draft := original
	draft.Ingredients = append([]domain.Ingredient{}, original.Ingredients[:len(original.Ingredients)-1]...)
	if _, err := recipe.ValidateGeneratedWater(draft, "z", basis, &original); err == nil || !strings.Contains(err.Error(), "separate additions") {
		t.Fatalf("omitted sparge water accepted: %v", err)
	}
	draft.Ingredients[len(draft.Ingredients)-1].Name = "Other water"
	if _, err := recipe.ValidateGeneratedWater(draft, "z", basis, &original); err == nil {
		t.Fatal("changed reference source accepted")
	}
}

func TestGeneratedWaterExplicitStages(t *testing.T) {
	r := source()
	catalog := domain.StartingWaterBasis{Basis: "catalog"}
	r.Ingredients = append(r.Ingredients, domain.Ingredient{Name: "Source starting water", Kind: "water", Unit: "L", Amount: 12.6, Use: "mash"})
	if _, err := recipe.ValidateGeneratedWater(r, "z", catalog, nil); err == nil {
		t.Fatal("newly generated water omitted its starting keg marker")
	}
	i := len(r.Ingredients) - 1
	r.Ingredients[i].Use = "starting keg"
	r.Ingredients[i].Name = "Reservoir water"
	if _, err := recipe.ValidateGeneratedWater(r, "z", catalog, nil); err == nil {
		t.Fatal("reservoir fill accepted as keg water")
	}
	r.Ingredients[i].Name = "Tap water"
	r.Ingredients[i].Minutes = 10
	if _, err := recipe.ValidateGeneratedWater(r, "z", catalog, nil); err == nil {
		t.Fatal("timed water accepted as starting charge")
	}
	r.Ingredients[i].Minutes = 0
	ref := source()
	ref.Ingredients = append(ref.Ingredients, domain.Ingredient{Name: "Tap water", Kind: "water", Unit: "L", Amount: 3})
	if _, err := recipe.ValidateGeneratedWater(r, "z", catalog, &ref); err == nil {
		t.Fatal("ambiguous source water was replaced")
	}
	r.Ingredients[i].Amount = 17
	if err := recipe.ValidateStartingWater(r, "z-series"); err == nil || !strings.Contains(err.Error(), "16.16") {
		t.Fatalf("device alias missed stock fill: %v", err)
	}
	r.Ingredients[i].Amount = 10
	r.BoilLiters = 15
	for _, use := range []string{"top-up", "top up", "post-boil top-up", "starter"} {
		test := r
		test.Ingredients = append(test.Ingredients, domain.Ingredient{Name: "Later water", Kind: "water", Unit: "L", Amount: 8, Use: use})
		if err := recipe.ValidateStartingWater(test, "z"); err == nil || !strings.Contains(err.Error(), "pre-boil") {
			t.Fatalf("%s counted as pre-boil water: %v", use, err)
		}
	}
}

func TestCatalogueWaterNeedsGrainInTheBasket(t *testing.T) {
	r := source()
	r.Ingredients = append(r.Ingredients,
		domain.Ingredient{Name: "Candi sugar", Kind: "fermentable", Type: "Sugar", Unit: "kg", Amount: 5},
		domain.Ingredient{Name: "Starting keg water", Kind: "water", Use: "starting keg", Unit: "L", Amount: 12.6})
	basis := domain.StartingWaterBasis{Basis: "catalog"}
	if _, err := recipe.ValidateGeneratedWater(r, "z", basis, nil); err != nil {
		t.Fatalf("kettle sugar added to grain absorption: %v", err)
	}
	r.Ingredients = r.Ingredients[1:]
	if _, err := recipe.ValidateGeneratedWater(r, "z", basis, nil); err == nil {
		t.Fatal("catalogue grain estimate accepted for kettle sugar alone")
	}
	r.Ingredients[0].Name, r.Ingredients[0].Type, r.Type = "Malt extract", "", "Extract"
	if _, err := recipe.ValidateGeneratedWater(r, "z", basis, nil); err == nil {
		t.Fatal("grain estimate accepted for an extract-only brew")
	}
}

func TestMachineVersionsCheckEditedKegWater(t *testing.T) {
	r := source()
	r.BoilLiters = 15
	r.Ingredients = append(r.Ingredients, domain.Ingredient{Name: "Tap water", Kind: "water", Use: "starting keg", Unit: "L", Amount: 12.6})
	for _, profile := range recipe.Profiles() {
		adapted, err := recipe.Translate(r, profile, 0)
		var reason string
		if err != nil {
			reason = err.Error()
		} else {
			reason = strings.Join(adapted.DeploymentBlockers, " ")
		}
		if !strings.Contains(reason, "pre-boil") || adapted.MachineRecipe != nil {
			t.Fatalf("%s allowed an impossible edited starting charge: program %v, reason %q", profile.ID, adapted.MachineRecipe != nil, reason)
		}
	}
}
