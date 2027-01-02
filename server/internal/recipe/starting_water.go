package recipe

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

const (
	// Catalog recipes that state their starting water use about 1 L plus 0.8 L
	// per kilogram of grain more than the finished batch, and never less than
	// 0.65 L per kilogram more. See README.md.
	startingWaterLossL  = 1.0
	startingWaterLPerKG = 0.8
	leastWaterLPerKG    = 0.6
	// More than this many times the estimate is probably a mistake.
	mostWaterRatio = 1.5
	// Those recipes are for the Z and Zymatic. A 5 L Pico uses its keg's fill line.
	smallBatchLiters = 5.0
	picoFillLiters   = 5.25
)

const (
	waterEstimated = "Starting keg water is an estimate. Check it in the recipe editor and adjust it for your equipment. A brewer whose keg can't hold this much gets a smaller batch."
	waterSeparate  = "Check the water in this recipe. It may be too little to make the batch."
	waterHigh      = "Check the water in this recipe. %s L is much more than this batch should need."
	waterSmall     = "Starting keg water was not estimated for this small batch. On a Pico, fill the brew keg to its fill line. For other brewers, add the amount in the recipe editor."
	waterPico      = "Starting keg water was not estimated. On a Pico, fill the brew keg to its fill line."
)

// FillStartingWater completes a generated recipe that leaves out its starting
// keg water, or has too little to make the batch. It returns a note for the
// person reviewing the draft, or "" when the recipe already has enough water.
func FillStartingWater(r domain.Recipe, model string) (domain.Recipe, string) {
	r.Ingredients = append([]domain.Ingredient(nil), r.Ingredients...)
	pico := model == "pico-c" || model == "pico-s" || model == "pico-pro"
	line, lines, grain := -1, 0, 0.0
	for i, in := range r.Ingredients {
		grain += mashLoadKG(in)
		if in.Kind == "water" {
			line = i
			lines++
		}
	}
	small := pico || r.BatchLiters <= smallBatchLiters
	least := r.BatchLiters
	if !small {
		least += leastWaterLPerKG * grain
	}
	estimate := math.Round((r.BatchLiters+startingWaterLossL+startingWaterLPerKG*grain)*10) / 10
	most := math.Max(mostWaterRatio*estimate, picoFillLiters)
	if water := startingKegWater(r); water > most {
		return r, fmt.Sprintf(waterHigh, liters(water))
	} else if water >= least {
		return r, ""
	}
	if lines > 1 {
		return r, waterSeparate
	}
	replaced := ""
	if lines == 1 {
		in := &r.Ingredients[line]
		use := strings.ToLower(strings.TrimSpace(in.Use))
		if !slices.Contains([]string{"", "mash", "strike", "starting keg"}, use) || strings.Contains(strings.ToLower(in.Name), "sparge") {
			return r, waterSeparate // The keg doesn't start with this water.
		}
		if in.Amount > most {
			return r, fmt.Sprintf(waterHigh, liters(in.Amount))
		}
		if in.Amount >= least {
			in.Use, in.Minutes = "starting keg", 0
			return r, ""
		}
		replaced = fmt.Sprintf("%s (%s L) was too little for this batch", in.Name, liters(in.Amount))
	}
	if small {
		note := waterSmall
		if pico {
			note = waterPico
		}
		if lines == 1 {
			r.Ingredients = append(r.Ingredients[:line], r.Ingredients[line+1:]...)
			note = replaced + " and was removed. " + note
		}
		return r, note
	}
	water := domain.Ingredient{Name: "Starting keg water", Kind: "water", Unit: "L", Use: "starting keg", Amount: estimate}
	if lines == 1 {
		r.Ingredients[line] = water
		return r, fmt.Sprintf("%s and was replaced with %s L. %s", replaced, liters(estimate), waterEstimated)
	}
	r.Ingredients = append(r.Ingredients, water)
	return r, waterEstimated
}

func liters(v float64) string { return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64) }
