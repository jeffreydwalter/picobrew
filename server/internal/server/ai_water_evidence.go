package server

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

// The model interprets the brewer's wording and cites it verbatim. Check the
// numbers and dimensions in that citation independently. Recognize common
// explicit labels to catch swapped volumes without requiring a fixed sentence.
var waterQuantity = regexp.MustCompile(`(?i)((?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?|\.[0-9]+)\s*((?:u\.?s\.?[ -]*)?(?:quarts?|qts?|gallons?|gal)|millilit(?:er|re)s?|ml|lit(?:er|re)s?|l)\b(?:\s*(?:/|per\s+)\s*(kilograms?|kg|pounds?|lbs?)\b)?`)

type waterLabel struct {
	role          string
	before, after *regexp.Regexp
}

func nearbyWaterLabel(role, label string) waterLabel {
	return waterLabel{
		role,
		regexp.MustCompile(`(?i)\b(?:` + label + `)\s*(?:(?:is|was|of|at|to|with)\s+|[:=]\s*)?$`),
		regexp.MustCompile(`(?i)^\s+(?:(?:of|as|for)\s+)?(?:` + label + `)\b`),
	}
}

var waterLabels = []waterLabel{
	nearbyWaterLabel("charge", `starting(?:\s+brew)?(?:\s+keg)?\s+(?:water|charge)|(?:fill|charge)\s+the\s+brew\s+keg`),
	nearbyWaterLabel("boil", `pre[ -]?boil(?:\s+(?:volume|target))?|up to the boil`),
	nearbyWaterLabel("absorption", `(?:grain |mash )?absorption(?: rate)?`),
	nearbyWaterLabel("loss", `(?:equipment|system)\s+loss(?:es)?|(?:in|to) (?:my|the|our) (?:lines|hoses)`),
	nearbyWaterLabel("other", `(?:finished\s+)?batch(?:\s+(?:size|volume))?|sparge(?:\s+water)?|(?:in the )?reservoir(?:\s+(?:water|fill))?|top[ -]?up(?:\s+water)?`),
}
var negatedWater = regexp.MustCompile(`(?i)\b(?:do not|don['’]t|never|should i)\s+(?:use|add|start with)\s*$`)

type waterReading struct {
	liters, tolerance float64
	start, end        int
	role              string
	rate              bool
}

func readWaterQuantities(prompt string) []waterReading {
	var readings []waterReading
	for _, m := range waterQuantity.FindAllStringSubmatchIndex(prompt, -1) {
		start, end := m[0], m[1]
		if start > 0 && strings.ContainsRune("0123456789.,/-", rune(prompt[start-1])) {
			continue // Don't interpret part of a negative, a fraction or a grouped number.
		}
		prefix, suffix := prompt[:start], prompt[end:]
		if negatedWater.MatchString(prefix) || strings.HasPrefix(strings.TrimSpace(suffix), "/") {
			continue
		}
		amount, err := strconv.ParseFloat(strings.ReplaceAll(prompt[m[2]:m[3]], ",", ""), 64)
		if err != nil {
			continue
		}
		unit := strings.ToLower(prompt[m[4]:m[5]])
		reading := waterReading{liters: amount, tolerance: 1e-8, start: start, end: end, rate: m[6] >= 0}
		switch {
		case strings.Contains(unit, "gal"), strings.Contains(unit, "qt"), strings.Contains(unit, "quart"):
			// A plain gallon has different US and imperial definitions.
			if unit[0] != 'u' {
				continue
			}
			reading.liters *= 3.785411784
			if !strings.Contains(unit, "gal") {
				reading.liters /= 4
			}
			reading.tolerance = 0.005 // Converted to the nearest 0.01 L.
		case strings.HasPrefix(unit, "m"):
			reading.liters /= 1000
		}
		if reading.rate {
			switch strings.ToLower(prompt[m[6]:m[7]])[0] {
			case 'p', 'l':
				reading.liters /= 0.45359237
				reading.tolerance = 0.005
			}
		}
		for _, label := range waterLabels {
			if label.before.MatchString(prefix) || label.after.MatchString(suffix) {
				reading.role = label.role
				break
			}
		}
		readings = append(readings, reading)
	}
	return readings
}

// Find a cited measurement. A differently labeled quantity cannot stand in
// for the declared one even if they have the same number.
func citedWater(readings []waterReading, start, end int, role string, value float64, skip int) int {
	match := -1
	for i, r := range readings {
		if r.rate != (role == "absorption") || (r.role != "" && r.role != role) || i == skip {
			continue
		}
		agrees := math.Abs(r.liters-value) <= r.tolerance
		if r.role == role && !agrees {
			return -1
		}
		if agrees && r.start >= start && r.end <= end {
			match = i
		}
	}
	return match
}

func validateWaterEvidence(basis domain.StartingWaterBasis, draft domain.Recipe, prompt string, reference *domain.Recipe) error {
	fill := recipe.StartingKegWater(draft)
	readings := readWaterQuantities(prompt)
	var charge, boil, absorption, loss bool
	for _, r := range readings {
		switch {
		case r.rate && (r.role == "" || r.role == "absorption"):
			absorption = true
		case !r.rate && r.role == "loss":
			loss = true
		case !r.rate && r.role == "charge":
			charge = true
			if math.Abs(fill-r.liters) > r.tolerance {
				return errors.New("the draft must match the brewer’s stated starting keg charge")
			}
		case !r.rate && r.role == "boil":
			boil = true
			if math.Abs(draft.BoilLiters-r.liters) > r.tolerance {
				return errors.New("the draft must preserve the brewer’s stated pre-boil volume")
			}
		}
	}
	switch basis.Basis {
	case "catalog", "fill-line":
		if charge {
			return errors.New("use the brewer’s supplied starting charge and identify its source")
		}
		if absorption && loss && (boil || reference != nil && reference.BoilLiters > 0) {
			return errors.New("calculate the starting charge from the supplied pre-boil volume, measured absorption and equipment loss")
		}
		return nil
	case "supplied", "measured":
		// Check the model's citation below. The recipe validator checks
		// reference charges, hardware fill lines and catalogue calculations.
	default:
		return nil
	}
	quote := strings.TrimSpace(basis.SourceQuote)
	start := strings.Index(prompt, quote)
	if quote == "" || start < 0 {
		return errors.New("quote the brewer’s water quantities verbatim from the request")
	}
	end := start + len(quote)
	if basis.Basis == "supplied" {
		if fill <= 0 || citedWater(readings, start, end, "charge", fill, -1) < 0 {
			return errors.New("cite the starting charge and its units in the request, for example “starting keg water: 12.4 L”")
		}
		return nil
	}
	if basis.AbsorptionLPerKG == nil || basis.EquipmentLossL == nil {
		return errors.New("provide both measured grain absorption and equipment loss")
	}
	absorptionIndex := citedWater(readings, start, end, "absorption", *basis.AbsorptionLPerKG, -1)
	lossIndex := citedWater(readings, start, end, "loss", *basis.EquipmentLossL, -1)
	if absorptionIndex < 0 || lossIndex < 0 {
		return errors.New("cite both measured quantities with units, for example “I absorb 0.7 L/kg and lose 0.5 L in my lines”")
	}
	validReference := reference != nil && math.Abs(draft.BoilLiters-reference.BoilLiters) <= 1e-8
	if draft.BoilLiters <= 0 || (!validReference && citedWater(readings, 0, len(prompt), "boil", draft.BoilLiters, lossIndex) < 0) {
		return errors.New("use the pre-boil volume from the reference recipe or cite it in the request")
	}
	return nil
}
