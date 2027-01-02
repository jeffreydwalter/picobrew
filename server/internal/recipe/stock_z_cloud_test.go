package recipe

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

func TestStockZCloudKeepsSourceSchedule(t *testing.T) {
	p, _ := supportedProfile("z")
	program := domain.MachineRecipe{
		Name: "Heat & chill", ID: "cloud", ZCloud: &domain.ZCloudProgram{StartWaterML: 12345},
		Steps: []domain.MachineStep{
			{Name: "Heat", Location: 0, TargetF: 202},
			{Name: "Attach chiller", Location: 6},
			{Name: "Chill", Location: 0, TargetF: 50, Minutes: 10, DrainMinutes: 3},
		},
	}
	saved := domain.Recipe{Name: program.Name, Kind: "native-program", SourceModel: "z", NativeProgram: &program}
	review, err := CompileStockZCloud(saved, p, 123)
	if err != nil {
		t.Fatal(err)
	}
	const expected = `{"ID":123,"Name":"Heat & chill","StartWater":12.345,"TypeCode":"Other","Steps":[{"Name":"Heat","Temp":202,"Time":0,"Location":0,"Drain":0},{"Name":"Attach chiller","Temp":0,"Time":0,"Location":6,"Drain":0},{"Name":"Chill","Temp":50,"Time":10,"Location":0,"Drain":3}]}`
	if string(review.Program) != expected || review.StartWaterML != 12345 || review.StepCount != 3 || len(review.Ingredients) != 0 {
		t.Fatalf("changed an original schedule or encoded an unsupported escape: %+v, %s", review, review.Program)
	}
	if !slices.Equal(review.Steps, program.Steps) {
		t.Fatalf("review differs from the original program: %+v", review.Steps)
	}
	for _, run := range []struct {
		profile string
		id      int32
	}{{"pico-s", 123}, {"z", 0}, {"z", -1}} {
		wrong, _ := supportedProfile(run.profile)
		if _, err := CompileStockZCloud(saved, wrong, run.id); err == nil {
			t.Fatal("invalid target accepted", run)
		}
	}
	program.ZCloud = nil
	if _, err := CompileStockZCloud(saved, p, 123); err == nil {
		t.Fatal("a native program with no cloud setup was treated as a cloud program")
	}
}

func TestStockZCloudScalesKegWaterWithIngredients(t *testing.T) {
	profile, _ := supportedProfile("z")
	r := domain.Recipe{Name: "Porter", BatchLiters: 5, Efficiency: 55,
		Ingredients: []domain.Ingredient{
			{Name: "Grain", Kind: "fermentable", Unit: "kg", Amount: 1, Use: "mash"},
			{Name: "Hop", Kind: "hop", Unit: "g", Amount: 5, Use: "boil", Minutes: 30},
			{Name: "Source starting water", Kind: "water", Unit: "L", Amount: 10, Use: "mash"},
		},
		Steps: []domain.RecipeStep{
			{Name: "Mash", Kind: "mash", TargetC: 65, Minutes: 60},
			{Name: "Boil", Kind: "boil", TargetC: 98, Minutes: 60},
		},
	}
	before, _ := json.Marshal(r)
	review, err := CompileStockZCloud(r, profile, 1)
	if err != nil {
		t.Fatal(err)
	}
	var wire stockZCloudProgram
	if err := json.Unmarshal(review.Program, &wire); err != nil {
		t.Fatal(err)
	}
	if review.StartWaterML != 16163 || wire.StartWater != 16.163 || wire.TypeCode != "Beer" || review.HopSlotsByMinute[30] != 1 ||
		math.Abs(review.BatchLiters/r.BatchLiters-review.Ingredients[1].Amount/r.Ingredients[1].Amount) > 1e-12 {
		t.Fatalf("incorrect scaled loading sheet: %+v, %s", review, review.Program)
	}
	var mash, hop bool
	for i, step := range wire.Steps {
		want := domain.MachineStep{Name: step.Name, Location: step.Location, TargetF: step.Temp, Minutes: step.Time, DrainMinutes: step.Drain}
		if got := review.Steps[i]; got != want {
			t.Fatalf("review step %d differs from stock wire schedule: %+v != %+v", i+1, got, want)
		}
		if step.Name == "Mash" && step.Location == 1 && step.Temp == 149 && step.Time == 60 {
			mash = true
		}
		if step.Name == "Hop slot 1" && step.Location == 2 && step.Time == 30 {
			hop = true
		}
	}
	after, _ := json.Marshal(r)
	if !mash || !hop || !bytes.Equal(before, after) {
		t.Fatal("incorrect stock routes or input was modified", string(review.Program))
	}
	r.BoilLiters = 12
	if _, err := CompileStockZCloud(r, profile, 1); err == nil {
		t.Fatal("published a sole 10 L starting charge for a 12 L pre-boil target")
	}
	r.Ingredients = r.Ingredients[:2]
	r.BoilLiters = 8
	if _, err := CompileStockZCloud(r, profile, 1); err == nil || !strings.Contains(err.Error(), "starting keg water") {
		t.Fatal("used brew yield or boil volume to guess starting water", err)
	}
}

func TestStockZCloudKettleLimit(t *testing.T) {
	profile, _ := supportedProfile("z")
	program := domain.MachineRecipe{
		Name: "Z temp limits", ID: "cloud", ZCloud: &domain.ZCloudProgram{IsBeer: true, StartWaterML: 13000},
		Steps: []domain.MachineStep{
			{Name: "Mash", Location: 1, TargetF: 149, Minutes: 60},
			{Name: "Warm keg", Location: 0, TargetF: 201, Minutes: 5},
			{Name: "Hot keg", Location: 0, TargetF: 212, Minutes: 20},
			{Name: "Keg at limit", Location: 0, TargetF: 202, Minutes: 15},
			{Name: "Hop", Location: 5, TargetF: 212, Minutes: 15},
			{Name: "Pause", Location: 6, TargetF: 212},
		},
	}
	saved := domain.Recipe{Name: program.Name, Kind: "native-program", SourceModel: "z", NativeProgram: &program}
	review, err := CompileStockZCloud(saved, profile, 123)
	if err != nil {
		t.Fatal(err)
	}
	const limitC = (202.0 - 32) / 1.8
	want := []StockZCloudTemperatureLimit{
		{Step: "Hot keg", RequestedC: 100, MaximumC: limitC},
		{Step: "Keg at limit", RequestedC: limitC, MaximumC: limitC},
	}
	if !slices.Equal(review.TemperatureLimits, want) {
		t.Fatalf("wrong kettle limits: got %+v, want %+v", review.TemperatureLimits, want)
	}
	if !slices.Equal(review.Steps, program.Steps) || !bytes.Contains(review.Program, []byte(`"Name":"Hot keg","Temp":212`)) {
		t.Fatal("reporting a kettle limit changed the recipe supplied to the brewer")
	}
}

func TestStockZCloudDoesNotRetainAnUnwantedHeatTarget(t *testing.T) {
	profile, _ := supportedProfile("z")
	r := domain.Recipe{Name: "Hot then cold", BatchLiters: 5, Efficiency: 55, SourceModel: "z",
		Ingredients: []domain.Ingredient{{Kind: "water", Name: "Water", Unit: "L", Use: "starting keg", Amount: 9}},
		Steps: []domain.RecipeStep{
			{Name: "Hot", Kind: "hold", Location: 1, TargetC: 65, Minutes: 3},
			{Name: "Cold", Kind: "unheated", Location: 1, Minutes: 3},
		},
	}
	if _, err := CompileStockZCloud(r, profile, 1); err == nil || !strings.Contains(err.Error(), "heating target") {
		t.Fatal("an unheated step after an active PID was allowed", err)
	}
	r.Steps[0].DrainMinutes = 2
	if _, err := CompileStockZCloud(r, profile, 1); err != nil {
		t.Fatal("the drain clears the previous heat target", err)
	}
}
