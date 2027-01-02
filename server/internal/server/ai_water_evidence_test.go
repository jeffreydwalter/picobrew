package server

import (
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

func TestSuppliedWaterEvidence(t *testing.T) {
	water := func(use string, liters float64) domain.Ingredient {
		return domain.Ingredient{Name: "Water", Kind: "water", Unit: "L", Use: use, Amount: liters}
	}
	splitCharge := []domain.Ingredient{
		water("starting keg", 9), water("starting keg", 3.4), water("sparge", 2),
	}
	const supplied = "starting keg water: 12.4 L"
	const waterPlan = "Starting keg water: 11.8 L. Sparge water: 12.4 L."
	for _, tc := range []struct {
		name, prompt, quote string
		rows                []domain.Ingredient
		valid               bool
	}{
		{"explicit split charge", "My " + supplied + ". Brew a porter.", supplied, splitCharge, true},
		{"volume before label", "Use 12.4 L starting keg water.", "12.4 L starting keg water", splitCharge, true},
		{"explicit US gallons", "Starting keg water: 3 US gal.", "Starting keg water: 3 US gal", []domain.Ingredient{water("starting keg", 11.36)}, true},
		{"grouped milliliters", "Starting keg water: 12,400 mL.", "Starting keg water: 12,400 mL", splitCharge, true},
		{"milliliters", "Starting keg water: 12400 mL.", "Starting keg water: 12400 mL", splitCharge, true},
		{"fabricated quote", "Make a porter.", supplied, splitCharge, false},
		{"wrong charge", supplied, supplied, []domain.Ingredient{water("starting keg", 10)}, false},
		{"sparge added to charge", supplied, supplied, []domain.Ingredient{water("starting keg", 10.4), water("sparge", 2)}, false},
		{"batch volume", "Make a 12.4 L batch.", "12.4 L batch", splitCharge, false},
		{"reservoir", "Put 12.4 L in the reservoir.", "12.4 L in the reservoir", splitCharge, false},
		{"numbers for two uses", waterPlan, waterPlan, splitCharge, false},
		{"explicit brew keg fill", "Fill the brew keg with 12.4 L.", "Fill the brew keg with 12.4 L", splitCharge, true},
		{"brewer already filled the keg", "I've already put 12.4 L in the keg for this brew.", "I've already put 12.4 L in the keg for this brew.", splitCharge, true},
		{"quantity in question", "Should I use 12.4 L starting keg water?", "12.4 L starting keg water", splitCharge, false},
		{"negated amount", "Do not use 12.4 L starting keg water.", "12.4 L starting keg water", splitCharge, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := domain.Recipe{BatchLiters: 9, Ingredients: tc.rows}
			basis := domain.StartingWaterBasis{Basis: "supplied", SourceQuote: tc.quote}
			err := validateWaterEvidence(basis, draft, tc.prompt, nil)
			if (err == nil) != tc.valid {
				t.Fatalf("validateWaterEvidence() error = %v, want valid = %t", err, tc.valid)
			}
		})
	}
}

func TestMeasuredWaterEvidence(t *testing.T) {
	const measurements = "Grain absorption: 0.8 L/kg. Equipment loss: 0 L."
	const complete = "Pre-boil volume: 12 L. " + measurements
	const swapped = "Pre-boil volume: 12 L. Grain absorption: 0 L/kg. Equipment loss: 0.8 L."
	const wrongVolume = "Batch volume: 12 L. " + measurements
	const unrelated = "Pre-boil volume: 12 L. Grain absorption and equipment loss unknown. Add 0.8 kg of malt and 0 L of sparge water."
	absorption, loss := 0.8, 0.0
	draft := domain.Recipe{
		BatchLiters: 9, BoilLiters: 12,
		Ingredients: []domain.Ingredient{
			{Name: "Malt", Kind: "fermentable", Type: "Grain", Unit: "kg", Amount: 2},
			{Name: "Starting water", Kind: "water", Use: "starting keg", Unit: "L", Amount: 13.6},
		},
	}
	for _, tc := range []struct {
		name, prompt, quote string
		reference           *domain.Recipe
		valid               bool
	}{
		{"explicit zero equipment loss", complete, complete, nil, true},
		{"pre-boil volume from reference", measurements, measurements, &domain.Recipe{BatchLiters: 9, BoilLiters: 12}, true},
		{"mismatching reference volume", measurements, measurements, &domain.Recipe{BatchLiters: 9, BoilLiters: 13}, false},
		{"guessed pre-boil volume", measurements, measurements, nil, false},
		{"batch labeled as pre-boil", wrongVolume, wrongVolume, nil, false},
		{"loss and absorption swapped", swapped, swapped, nil, false},
		{"numbers describe unrelated additions", unrelated, unrelated, nil, false},
		{"model invented source", "Use my regular equipment.", complete, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			basis := domain.StartingWaterBasis{
				Basis: "measured", SourceQuote: tc.quote,
				AbsorptionLPerKG: &absorption, EquipmentLossL: &loss,
			}
			err := validateWaterEvidence(basis, draft, tc.prompt, tc.reference)
			if (err == nil) != tc.valid {
				t.Fatalf("validateWaterEvidence() error = %v, want valid = %t", err, tc.valid)
			}
		})
	}
}

func TestConversationalWaterMeasurements(t *testing.T) {
	const source = "I absorb 0.4 US qt/lb. I lose 0.5 L in my lines. Bring 12 L up to the boil."
	const prompt = "Make a pale ale for my Z. " + source
	const usQuartLiters = 0.946352946
	const poundKG = 0.45359237
	draft := domain.Recipe{BatchLiters: 9, BoilLiters: 12,
		Ingredients: []domain.Ingredient{
			{Name: "Malt", Kind: "fermentable", Type: "Grain", Unit: "kg", Amount: 2},
			{Name: "Starting keg water", Kind: "water", Use: "starting keg", Unit: "L", Amount: 14.2},
		},
	}
	const normalizedRate = 0.4 * usQuartLiters / poundKG
	for _, tc := range []struct {
		name             string
		absorption, loss float64
		valid            bool
	}{
		{"correct conversion", normalizedRate, 0.5, true},
		{"unconverted absorption", 0.4, 0.5, false},
		{"unquoted loss", normalizedRate, 0.2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			basis := domain.StartingWaterBasis{
				Basis: "measured", SourceQuote: source,
				AbsorptionLPerKG: &tc.absorption, EquipmentLossL: &tc.loss,
			}
			err := validateWaterEvidence(basis, draft, prompt, nil)
			if (err == nil) != tc.valid {
				t.Fatalf("error = %v, want valid = %t", err, tc.valid)
			}
		})
	}
}

func TestWaterBasisRespectsExplicitInputs(t *testing.T) {
	draft := domain.Recipe{BatchLiters: 9.46, Ingredients: []domain.Ingredient{
		{Name: "Starting water", Kind: "water", Use: "starting keg", Unit: "L", Amount: 12.7},
	}}
	const measured = "Grain absorption 0.7 L/kg, equipment loss 0.5 L"
	for _, tc := range []struct {
		name, basis, prompt string
		ref                 *domain.Recipe
		valid               bool
	}{
		{"catalog bypassing charge", "catalog", "Use 13.2 L starting water.", nil, false},
		{"Pico mark bypassing charge", "fill-line", "Use 13.2 L starting water.", nil, false},
		{"catalog omitting stated pre-boil", "catalog", "Use a 15 L pre-boil volume with my usual grain bill.", nil, false},
		{"catalog bypassing measured calculation", "catalog", "Pre-boil 10.5 L. " + measured, nil, false},
		{"catalog bypassing measured calculation with source pre-boil", "catalog", measured, &domain.Recipe{BoilLiters: 10.5}, false},
		{"reference corroborated by brewer", "reference", "Starting water: 12.7 L.", &draft, true},
		{"unrelated quantities on catalogue draft", "catalog", "For a 9.46 L batch, leave 0.5 L in the reservoir.", nil, true},
		{"Pico fill line without a stated charge", "fill-line", "Make a Pico beer.", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateWaterEvidence(domain.StartingWaterBasis{Basis: tc.basis}, draft, tc.prompt, tc.ref)
			if (err == nil) != tc.valid {
				t.Fatalf("error = %v, want valid = %t", err, tc.valid)
			}
		})
	}
}
