package recipe

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

// Finished-volume range of the Z/Zymatic catalogue sample, in US gallons.
// The regression also checks that each estimated recipe has absorptive grist.
const (
	minWaterSampleL = 1.45 * 3.785411784
	maxWaterSampleL = 4.20 * 3.785411784
)

// ValidateStartingWater checks explicitly identified keg charges. Give other
// water rows the benefit of the doubt if their stage is unspecified.
func ValidateStartingWater(r domain.Recipe, model string) error {
	fill := StartingKegWater(r)
	if fill == 0 {
		return nil
	}
	for _, in := range r.Ingredients {
		if in.Kind != "water" || in.Unit != "L" || !strings.EqualFold(strings.TrimSpace(in.Use), "starting keg") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(in.Name)) {
		case "reservoir", "reservoir water", "reservoir fill", "sparge", "sparge water", "top-up", "top up", "top-up water", "top up water", "post-boil water":
			return fmt.Errorf("%q cannot be counted as starting keg water. Keep its separate use", in.Name)
		}
		if in.Minutes != 0 {
			return fmt.Errorf("starting keg water is charged before the brew. Use 0 minutes for %q", in.Name)
		}
	}
	limit := stockKegFillLimit(model)
	if model != "" && limit == 0 {
		return fmt.Errorf("no working keg fill is available for %s", model)
	}
	if limit > 0 && fill > limit+1e-9 {
		return fmt.Errorf("starting keg water %.2f L exceeds the %.2f L working fill for %s", fill, limit, model)
	}
	preBoil, batch := brewingWaterVolumes(r)
	// Recipe editors and providers can report brewing volumes to centiliters.
	// Compare their rounded lower bounds without relaxing the stock fill limit.
	if preBoil+1e-9 < math.Min(r.BoilLiters, math.Round(r.BoilLiters*100)/100) {
		return fmt.Errorf("the %.2f L of water available before boiling cannot supply the stated %.2f L pre-boil volume. Review the starting charge and any separate additions", preBoil, r.BoilLiters)
	}
	if batch+1e-9 < math.Min(r.BatchLiters, math.Round(r.BatchLiters*100)/100) {
		return fmt.Errorf("the %.2f L of brewing water cannot supply the stated %.2f L finished batch. Review the starting charge and any separate additions", batch, r.BatchLiters)
	}
	return nil
}

// Count the water that could reach the wort by each point in the brew. Named
// stages are independent of water chemistry and the brew keg fill limit.
func brewingWaterVolumes(r domain.Recipe) (float64, float64) {
	var preBoil, batch float64
	for _, in := range r.Ingredients {
		if in.Kind != "water" || in.Unit != "L" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(in.Use)) {
		case "reservoir", "cleaning", "rinse", "starter":
			continue
		case "post-boil", "post boil", "top-up", "top up", "post-boil top-up", "fermenter", "primary", "secondary", "bottling":
			// Water explicitly added later can't contribute to the pre-boil volume.
		default:
			preBoil += in.Amount
		}
		batch += in.Amount
	}
	return preBoil, batch
}

// ValidateGeneratedWater verifies a provider's stated starting charge against
// its declared basis. The returned note travels with the editable recipe.
func ValidateGeneratedWater(r domain.Recipe, model string, basis domain.StartingWaterBasis, reference *domain.Recipe) (string, error) {
	fill := StartingKegWater(r)
	if fill == 0 {
		return "", errors.New(`include starting keg water in liters with use "starting keg" and state how the quantity was determined`)
	}
	rowCount := waterRowCount(r)
	for _, in := range r.Ingredients {
		if !startingWaterRow(in, rowCount) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(in.Use), "starting keg") && basis.Basis != "reference" {
			return "", errors.New(`identify the generated starting water with use "starting keg"`)
		}
	}
	if err := ValidateStartingWater(r, model); err != nil {
		return "", err
	}

	switch basis.Basis {
	case "reference":
		return validateReferenceCharge(r, reference, fill)
	case "measured":
		return validateMeasuredCharge(r, basis, fill)
	case "catalog":
		return validateCatalogCharge(r, model, reference, fill)
	case "supplied":
		// The request layer binds this basis to the brewer's explicit quantity.
		return fmt.Sprintf("Starting keg water supplied by the brewer is %g L.", fill), nil
	case "fill-line":
		if model != "pico-c" && model != "pico-s" && model != "pico-pro" {
			return "", errors.New("the marked fill-line basis requires a specific Pico C, S or Pro")
		}
		limit := stockKegFillLimit(model)
		if math.Abs(fill-limit) > 0.01 {
			return "", fmt.Errorf("the marked %s keg fill line is %.3f L, but the recipe specifies %.3f L", model, limit, fill)
		}
		return fmt.Sprintf("Starting keg water uses the marked %s brew-keg fill line (%g L).", model, fill), nil
	default:
		return "", errors.New("provide a starting water basis of reference, supplied, measured, fill-line or catalog")
	}
}

func validateReferenceCharge(r domain.Recipe, reference *domain.Recipe, fill float64) (string, error) {
	if reference == nil || StartingKegWater(*reference) == 0 {
		return "", errors.New("the selected reference does not state a starting keg charge")
	}
	original := StartingKegWater(*reference)
	if math.Abs(reference.BatchLiters-r.BatchLiters) > 0.001 || math.Abs(original-fill) > 0.001 {
		return "", fmt.Errorf("preserve the reference batch (%.3f L) and starting keg charge (%.3f L), or provide measured inputs for the changed batch", reference.BatchLiters, original)
	}
	if !sameReferenceWater(*reference, r) {
		return "", errors.New("preserve the reference water sources, their uses and their quantities, including separate additions")
	}
	return fmt.Sprintf("Starting keg water from %q for its %.3f L batch is %g L.", reference.Name, reference.BatchLiters, fill), nil
}

// Basket capacity follows physical placement. Water absorption applies only to
// mash solids: dissolved extracts and sugars do not retain brewing liquor.
func waterAbsorbingGrainKG(r domain.Recipe) float64 {
	var kg float64
	for _, in := range r.Ingredients {
		typ := strings.ToLower(strings.TrimSpace(in.Type))
		use := strings.ToLower(strings.TrimSpace(in.Use))
		if in.Kind == "fermentable" {
			if kettleFermentable(typ) || typ == "liquid extract" || use == "starter" || use == "fermenter" || use == "primary" || use == "secondary" {
				continue
			}
			if strings.EqualFold(r.Type, "Extract") && typ == "" && use != "mash" && use != "steep" {
				continue
			}
		}
		kg += mashLoadKG(in)
	}
	return kg
}

func validateMeasuredCharge(r domain.Recipe, basis domain.StartingWaterBasis, fill float64) (string, error) {
	if r.BoilLiters <= 0 || basis.AbsorptionLPerKG == nil || basis.EquipmentLossL == nil {
		return "", errors.New("a measured calculation requires pre-boil liters, grain absorption in L/kg and equipment loss in liters")
	}
	absorption, loss := *basis.AbsorptionLPerKG, *basis.EquipmentLossL
	if !finite(absorption) || absorption < 0 || !finite(loss) || loss < 0 {
		return "", errors.New("absorption and equipment loss must be finite and nonnegative")
	}
	preBoilWater, _ := brewingWaterVolumes(r)
	if preBoilWater > fill+1e-9 {
		return "", errors.New("a measured full-volume calculation cannot assign separate sparge or unclassified water to the starting keg. Use the brewer's stated charge")
	}
	grain := waterAbsorbingGrainKG(r)
	want := r.BoilLiters + grain*absorption + loss
	if math.Abs(fill-want) > 0.001 && math.Abs(fill-math.Round(want*100)/100) > 1e-9 {
		return "", fmt.Errorf("the stated pre-boil volume, absorption and equipment loss imply %.3f L starting water, but the recipe specifies %.3f L", want, fill)
	}
	return fmt.Sprintf("Starting keg water, %g L, calculated from %g L pre-boil + %g kg mash load × %g L/kg measured absorption + %g L measured equipment loss.", fill, r.BoilLiters, grain, absorption, loss), nil
}

func validateCatalogCharge(r domain.Recipe, model string, reference *domain.Recipe, fill float64) (string, error) {
	if model != "" && model != "z" && model != "z-series" && model != "zymatic" {
		return "", fmt.Errorf("the Z/Zymatic catalogue calculation cannot supply starting water for %s", model)
	}
	if reference != nil && StartingKegWater(*reference) > 0 {
		return "", errors.New("the selected reference states starting water. Use its recorded charge or measured inputs for a changed recipe")
	}
	if reference != nil && waterRowCount(*reference) != 0 {
		return "", errors.New("the selected reference contains unassigned or separate water additions. Establish its starting charge before using a full-volume calculation")
	}
	grain := waterAbsorbingGrainKG(r)
	if grain <= 0 || r.BatchLiters < minWaterSampleL-1e-9 || r.BatchLiters > maxWaterSampleL+1e-9 {
		return "", errors.New("the Z/Zymatic catalogue calculation requires a measured grain bill and a 1.45–4.20 US gal finished batch")
	}
	_, totalWater := brewingWaterVolumes(r)
	if totalWater > fill+1e-9 || (r.BoilLiters > 0 && r.BoilLiters < r.BatchLiters) {
		return "", errors.New("the Z/Zymatic catalogue calculation assumes a full-volume brew. Account for staged additions separately")
	}
	baseline := r.BatchLiters + 1
	volumeBasis := fmt.Sprintf("%g L finished batch + 1 L loss allowance", r.BatchLiters)
	if r.BoilLiters > baseline {
		baseline = r.BoilLiters
		volumeBasis = fmt.Sprintf("%g L declared pre-boil volume", r.BoilLiters)
	}
	want := math.Round((baseline+0.8*grain)*10) / 10
	if want > stockKegFillLimit("z") {
		return "", fmt.Errorf("the catalogue estimate %.1f L exceeds the %.2f L working fill of the stock Z/Zymatic keg", want, stockKegFillLimit("z"))
	}
	if math.Abs(fill-want) > 1e-6 {
		return "", fmt.Errorf("the catalogue calculation gives %.1f L starting water, but the recipe specifies %.3f L", want, fill)
	}
	return fmt.Sprintf("Starting keg water is a Z/Zymatic catalogue estimate of %.1f L, rounded to 0.1 L, using %s and %g kg mash load × 0.8 L/kg assumed absorption. Adjust for measured equipment losses.", want, volumeBasis, grain), nil
}

// Reference-based drafts may modernize the marker on a legacy keg charge.
// Distinct sources and stages, including non-keg water, must survive intact.
func sameReferenceWater(source, draft domain.Recipe) bool {
	type sourceStage struct{ name, use string }
	balance := make(map[sourceStage]float64)
	for i, r := range []domain.Recipe{source, draft} {
		rows := waterRowCount(r)
		for _, in := range r.Ingredients {
			if in.Kind != "water" || in.Unit != "L" {
				continue
			}
			key := sourceStage{strings.ToLower(strings.TrimSpace(in.Name)), strings.ToLower(strings.TrimSpace(in.Use))}
			if startingWaterRow(in, rows) {
				key.use = "starting keg"
				switch key.name {
				case "source starting water", "scaled source water (reference)", "starting keg water", "brewing water":
					key.name = "starting keg water"
				}
			}
			amount := in.Amount
			if i == 1 {
				amount = -amount
			}
			balance[key] += amount
		}
	}
	for _, difference := range balance {
		if math.Abs(difference) > 0.001 {
			return false
		}
	}
	return true
}
