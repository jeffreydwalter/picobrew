package recipe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

// StockZCloudReview binds the loading quantities to the exact ZRecipe body
// served when the stock brewer selects this library revision on its dial.
type StockZCloudReview struct {
	Name              string                        `json:"name"`
	StepCount         int                           `json:"step_count"`
	StartWaterML      int                           `json:"start_water_ml"`
	BatchLiters       float64                       `json:"batch_liters,omitempty"`
	Ingredients       []domain.Ingredient           `json:"ingredients,omitempty"`
	HopSlotsByMinute  map[int]int                   `json:"hop_slots_by_minute,omitempty"`
	Steps             []domain.MachineStep          `json:"steps"`
	TemperatureLimits []StockZCloudTemperatureLimit `json:"temperature_limits,omitempty"`
	LabelChanges      []StockZLabelChange           `json:"label_changes,omitempty"`
	Program           json.RawMessage               `json:"-"`
}

type StockZCloudTemperatureLimit struct {
	Step       string  `json:"step"`
	RequestedC float64 `json:"requested_c"`
	MaximumC   float64 `json:"maximum_c"`
}

type stockZCloudStep struct {
	Name     string
	Temp     int
	Time     int
	Location int
	Drain    int
}

type stockZCloudProgram struct {
	ID         int32
	Name       string
	StartWater float64
	TypeCode   string
	Steps      []stockZCloudStep
}

func CompileStockZCloud(saved domain.Recipe, profile domain.Profile, id int32) (StockZCloudReview, error) {
	var review StockZCloudReview
	if profile.ID != "z" || id <= 0 {
		return review, errors.New("stock Z recipe sync requires a Z profile and a positive menu ID")
	}
	if IsNative(saved) && (saved.NativeProgram == nil || saved.NativeProgram.ZCloud == nil) {
		return review, errors.New("choose an original Z cloud schedule or an ingredient recipe with starting keg water")
	}
	plan, err := Translate(saved, profile, 0)
	if err != nil {
		return review, err
	}
	if !plan.CanDeploy || plan.MachineRecipe == nil {
		return review, fmt.Errorf("cannot publish this Z recipe: %s", strings.Join(plan.DeploymentBlockers, " "))
	}
	program, changes := stockZDialProgram(plan, 31)
	review.LabelChanges = changes
	if program.ZCloud == nil {
		// Use the same scaled ingredient bill that supplies the loading sheet.
		// Batch yield, pre-boil volume and the OEM parser default are different
		// quantities and cannot supply a missing starting water measurement.
		hardware, _ := supportedProfile("z")
		if err := ValidateCapacity(plan.Recipe, hardware); err != nil {
			return review, err
		}
		water := startingKegWater(plan.Recipe)
		if water <= 0 {
			return review, errors.New("add starting keg water to the recipe before publishing it to a stock Z")
		}
		// The stock keg fill ceiling falls between two whole milliliters.
		ml := min(int(math.Round(water*1000)), int(math.Floor(stockKegFillLimit("z")*1000)))
		program.ZCloud = &domain.ZCloudProgram{IsBeer: true, StartWaterML: ml}
		heated := false
		for i, step := range program.Steps {
			// Canonical targets use 0 for unheated; stock Z retains an active
			// PID when a step omits its target. A positive drain clears it.
			if step.TargetF == 0 && heated {
				return review, fmt.Errorf("stock Z cannot turn off the previous heating target for %q", step.Name)
			}
			heated = step.TargetF > 0 && step.DrainMinutes == 0
			program.Steps[i].Location-- // canonical 1–6 → cloud 0–5; 6 means pause in cloud
		}
		review.BatchLiters = plan.Recipe.BatchLiters
		review.Ingredients = plan.Recipe.Ingredients
		review.HopSlotsByMinute = plan.HopSlotsByMinute
	}
	if err := program.ValidateZCloud(); err != nil {
		return StockZCloudReview{}, err
	}
	wire := stockZCloudProgram{
		ID: id, Name: program.Name, StartWater: float64(program.ZCloud.StartWaterML) / 1000,
		TypeCode: "Beer", Steps: make([]stockZCloudStep, 0, len(program.Steps)),
	}
	if !program.ZCloud.IsBeer {
		wire.TypeCode = "Other"
	}
	for _, s := range program.Steps {
		wire.Steps = append(wire.Steps, stockZCloudStep{Name: s.Name, Temp: s.TargetF, Time: s.Minutes, Location: s.Location, Drain: s.DrainMinutes})
		// The cloud compiler applies the 94.45 °C cap to the kettle only,
		// then truncates to whole °F. The later pressure-based limit on all
		// active steps is calculated by the brewer; it is unknown to the Hub.
		if s.Location == 0 && s.TargetF >= 202 {
			review.TemperatureLimits = append(review.TemperatureLimits, StockZCloudTemperatureLimit{
				Step: s.Name, RequestedC: float64(s.TargetF-32) / 1.8, MaximumC: (202.0 - 32) / 1.8,
			})
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // the original parser rejects active Unicode escapes
	if err := enc.Encode(wire); err != nil {
		return StockZCloudReview{}, err
	}
	body := bytes.TrimSpace(b.Bytes())
	if len(body) > 4095 {
		return StockZCloudReview{}, errors.New("recipe exceeds the stock Z download buffer")
	}
	review.Name, review.StepCount, review.StartWaterML = program.Name, len(program.Steps), program.ZCloud.StartWaterML
	review.Steps = slices.Clone(program.Steps)
	review.Program = body
	return review, nil
}
