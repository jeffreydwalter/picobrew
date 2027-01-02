package recipe

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

func TestLongProgramMakerFiles(t *testing.T) {
	profile, _ := supportedProfile("z")
	program := domain.ZProgram{Name: "Long program", IsBeer: true}
	for i := range domain.MaxZProgramSteps {
		program.Steps = append(program.Steps, domain.ZProgramStep{Name: fmt.Sprintf("Pause %d", i+1), Type: 2})
	}
	raw, err := json.Marshal(program)
	if err != nil {
		t.Fatal(err)
	}
	items, err := Import(raw, "json")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Translate(items[0], profile, 0)
	if err != nil || !plan.CanDeploy || !reflect.DeepEqual(plan.MachineRecipe.ZProgram, &program) {
		t.Fatalf("20-step standalone schedule changed: %+v, %v", plan, err)
	}
	out, err := ExportZProgram(items[0], profile)
	if err != nil || string(out) != string(raw) {
		t.Fatalf("stock file at exactly 64 JSON entries: %s, %v", out, err)
	}
	seconds := 0
	items[0].NativeProgram.ZProgram.Steps[0].Time = &seconds
	if _, err := ExportZProgram(items[0], profile); err == nil || !strings.Contains(err.Error(), "JSON memory") {
		t.Fatalf("stock receiver has no space for a 65th entry: %v", err)
	}
	if _, err := Translate(items[0], profile, 0); err != nil {
		t.Fatalf("standalone target inherited the stock JSON limit: %v", err)
	}
	program.Steps = append(program.Steps, program.Steps[0])
	if err := program.Validate(); err == nil {
		t.Fatal("accepted a 21st standalone step")
	}
}

func TestStockZStepLimitMessage(t *testing.T) {
	hold, drain, location := 600, 0, 1
	active := domain.ZProgramStep{Name: "Mash", Type: 1, Time: &hold, Location: &location, Temp: json.RawMessage("65"), Drain: &drain}
	pause := domain.ZProgramStep{Name: "Pause", Type: 2}
	for _, test := range []struct {
		active, pauses int
		fits           bool
	}{{8, 0, true}, {8, 1, true}, {6, 6, true}, {9, 0, false}, {8, 2, false}} {
		program := domain.ZProgram{Name: "Limit", IsBeer: true}
		for range test.active {
			program.Steps = append(program.Steps, active)
		}
		for range test.pauses {
			program.Steps = append(program.Steps, pause)
		}
		_, err := encodeStockZProgram(domain.MachineRecipe{ZProgram: &program})
		if test.fits {
			if err != nil {
				t.Errorf("%d active steps and %d pauses: %v", test.active, test.pauses, err)
			}
			continue
		}
		want := fmt.Sprintf("active steps: %d of at most 8, plus pauses: %d", test.active, test.pauses)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "remove or combine steps") {
			t.Errorf("%d active steps and %d pauses: %v", test.active, test.pauses, err)
		}
	}
}

func TestProgramMakerExchangeAndTargetLimits(t *testing.T) {
	const data = `{"Name":"Test","IsMetric":true,"IsBeer":false,"UsePicoPakMode":true,"Steps":[{"Name":"Adjunct 4","StepType":1,"Location":6,"Temp":64.21,"Time":5401,"Drain":37},{"Name":"Operator","StepType":2},{"Name":"Unheated","StepType":1,"Location":1,"Temp":null,"Time":0,"Drain":0}]}`
	items, err := Import([]byte(data), "json")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range Profiles() {
		plan, err := Translate(items[0], p, 0)
		if err != nil || plan.CanDeploy != (p.ID == "z") {
			t.Fatal(p.ID, err, plan.DeploymentBlockers)
		}
	}
	out, err := Export(items[0], "z-program")
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if json.Unmarshal([]byte(data), &want) != nil || json.Unmarshal(out, &got) != nil || !reflect.DeepEqual(want, got) {
		t.Fatal(string(out))
	}
	for _, bad := range []string{strings.Replace(data, `"StepType":2`, `"StepType":2,"Location":1`, 1), strings.Replace(data, `"Location":6`, `"Location":0`, 1), strings.Replace(data, `"Time":5401`, `"Time":-1`, 1), strings.Replace(data, `"Drain":37`, `"Drain":7201`, 1), strings.Replace(data, `"IsBeer":false,`, "", 1), strings.Replace(data, `"Temp":64.21`, `"Temp":100`, 1)} {
		if _, err := Import([]byte(bad), "json"); err == nil {
			t.Fatal("malformed program accepted", bad)
		}
	}
	r := items[0]
	s := r.NativeProgram.ZProgram.Steps[0]
	r.NativeProgram.ZProgram.Steps = nil
	for range 9 {
		r.NativeProgram.ZProgram.Steps = append(r.NativeProgram.ZProgram.Steps, s)
	}
	if err := Validate(r); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(r, "z-program"); err == nil {
		t.Fatal("stock decoder cannot fit nine fully populated active steps")
	}
}

func TestExportIngredientProgramUsesCompiledZRoutes(t *testing.T) {
	r := domain.Recipe{Name: "Test", BatchLiters: 5, Efficiency: 55, Ingredients: []domain.Ingredient{{Name: "Malt", Kind: "fermentable", Use: "mash", Unit: "kg", Amount: 1}}, Steps: []domain.RecipeStep{{Name: "Mash", Kind: "mash", TargetC: 65, Minutes: 60}, {Name: "Boil", Kind: "boil", TargetC: 100, Minutes: 60}}}
	b, err := Export(r, "z-program")
	if err != nil {
		t.Fatal(err)
	}
	var p domain.ZProgram
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Steps {
		if s.Name == "Mash" && *s.Location == 2 && *s.Time == 3600 {
			return
		}
	}
	t.Fatal("lost the mash route or timing", p)
}

func TestStockZDialLabelsKeepLibraryNamesAndBrewInstructions(t *testing.T) {
	profile, _ := supportedProfile("z")
	r := domain.Recipe{Name: "Weekend pale ale brewed for the club", BatchLiters: 8, Efficiency: 60, SourceModel: "z",
		Ingredients: []domain.Ingredient{{Name: "Water", Kind: "water", Use: "starting keg", Amount: 10, Unit: "L"}},
		Steps: []domain.RecipeStep{
			{Name: "Single Step Infusion Mash", Kind: "mash", Location: 2, TargetC: 65, Minutes: 40},
			{Name: "Hydrolysis/Extraction", Kind: "mash", Location: 2, TargetC: 67, Minutes: 15},
			{Name: "A long cereal rest before transfer", Kind: "mash", Location: 2, TargetC: 70, Minutes: 3},
			{Name: "A long cereal rest before mash-out", Kind: "mash", Location: 2, TargetC: 72, Minutes: 4},
			{Name: "A long cereal rest", Kind: "mash-out", Location: 2, TargetC: 75, Minutes: 5, DrainMinutes: 2},
		},
	}
	before, _ := json.Marshal(r)
	plan, err := Translate(r, profile, 0)
	if err != nil {
		t.Fatal(err)
	}
	wire, changes, err := EncodeStockZPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	var program domain.ZProgram
	if err := json.Unmarshal(wire, &program); err != nil {
		t.Fatal(err)
	}
	want := []string{"Mash", "Hydrolysis/Extract", "A long cereal rest 2", "A long cereal rest 3", "A long cereal rest"}
	if program.Name != "Weekend pale ale" || len(changes) != 5 || changes[0].Step != 0 || changes[0].Source != r.Name || changes[0].Label != program.Name {
		t.Fatalf("unexpected title or changes: %+v, %+v", program, changes)
	}
	cloud, err := CompileStockZCloud(r, profile, 1)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range plan.MachineRecipe.Steps {
		direct := program.Steps[i]
		menu := cloud.Steps[i]
		if direct.Name != want[i] || menu.Name != want[i] || len(direct.Name) > 20 {
			t.Fatalf("step %d: direct %q, menu %q, want %q", i+1, direct.Name, menu.Name, want[i])
		}
		var c float64
		if err := json.Unmarshal(direct.Temp, &c); err != nil || c != float64(s.TargetF-32)/1.8 ||
			*direct.Time != s.Minutes*60 || *direct.Drain != s.DrainMinutes*60 || *direct.Location != s.Location ||
			menu.TargetF != s.TargetF || menu.Minutes != s.Minutes || menu.DrainMinutes != s.DrainMinutes || menu.Location != s.Location-1 {
			t.Fatalf("step %d changed its brew instructions", i+1)
		}
		if i < 4 && (changes[i+1] != (StockZLabelChange{Source: r.Steps[i].Name, Label: want[i], Step: i + 1}) || changes[i+1] != cloud.LabelChanges[i+1]) {
			t.Fatalf("step %d review differs: %+v, %+v", i+1, changes, cloud.LabelChanges)
		}
	}
	after, _ := json.Marshal(r)
	if string(before) != string(after) || plan.Recipe.Steps[0].Name != "Single Step Infusion Mash" || plan.MachineRecipe.Steps[0].Name == "Mash" {
		t.Fatal("compiling stock labels changed the source or standalone plan")
	}
}

func TestStockZExportPreservesUnheatedMeaning(t *testing.T) {
	p, _ := supportedProfile("z")
	rinse := domain.RecipeStep{Name: "Rinse", Kind: "unheated", Location: 1, Minutes: 5}
	mash := domain.RecipeStep{Name: "Mash", Kind: "mash", Location: 2, TargetC: 65, Minutes: 60}
	r := domain.Recipe{Name: "Test", BatchLiters: 5, Efficiency: 55, Steps: []domain.RecipeStep{rinse, mash}}
	data, err := ExportZProgram(r, p)
	if err != nil {
		t.Fatal(err)
	}
	var prog domain.ZProgram
	if err := json.Unmarshal(data, &prog); err != nil {
		t.Fatal(err)
	}
	if string(prog.Steps[0].Temp) != "null" {
		t.Fatal("unheated step became a numeric temperature", string(data))
	}
	r.Steps = []domain.RecipeStep{mash, rinse}
	if _, err := ExportZProgram(r, p); err == nil || !strings.Contains(err.Error(), "turn off") {
		t.Fatal("converted heater-off command into the stock target carryover", err)
	}
	plan, err := Translate(r, p, 0)
	if err != nil || !plan.CanDeploy || plan.MachineRecipe.Steps[1].TargetF != 0 {
		t.Fatal("standalone Z lost unheated circulation", err)
	}
}

func TestStockZExportChecksNativeHeatAcrossPauseAndDrain(t *testing.T) {
	const input = `{"Name":"Stock test","IsBeer":true,"UsePicoPakMode":false,"Steps":[{"Name":"Mash","StepType":1,"Location":2,"Temp":65,"Time":90,"Drain":0},{"Name":"Check","StepType":2},{"Name":"Cold","StepType":1,"Location":1,"Temp":null,"Time":15,"Drain":0}]}`
	for _, target := range []string{"null", "0", "-4"} {
		raw := strings.Replace(input, `"Temp":null`, `"Temp":`+target, 1)
		r, err := Import([]byte(raw), "json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Export(r[0], "z-program"); err == nil || !strings.Contains(err.Error(), "turn off") {
			t.Fatal("stock target carryover", err)
		}
		profile, _ := supportedProfile("z")
		if plan, err := Translate(r[0], profile, 0); err != nil || !plan.CanDeploy {
			t.Fatal("standalone NoTarget unavailable", err)
		}
		withDrain := strings.Replace(raw, `"Drain":0`, `"Drain":15`, 1)
		r, err = Import([]byte(withDrain), "json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Export(r[0], "z-program"); err != nil {
			t.Fatal("positive native drain already cleared PID", err)
		}
	}
}

func TestExtendedZNamesPreserveRecipeAndProgram(t *testing.T) {
	profile, _ := supportedProfile("z")
	r := domain.Recipe{ID: "same-mash", Name: "House ale", SourceModel: "z", BatchLiters: 9, Efficiency: 68, Steps: []domain.RecipeStep{
		{Name: "Single Step Infusion Mash", Kind: "mash", Location: 2, TargetC: 65, Minutes: 45, DrainMinutes: 2},
		{Name: "Hops", Kind: "hop", Location: 3, TargetC: 94, Minutes: 15},
	}}
	before, _ := json.Marshal(r)
	legacy, err := Translate(r, profile, 0)
	if err != nil || !legacy.CanDeploy || len(legacy.MachineRecipe.Steps[0].Name) != 21 {
		t.Fatalf("legacy compilation: %+v, %v", legacy, err)
	}
	caps := domain.Capabilities{Model: "z-series", ZProgramMaker: true, ZProgramLabelBytes: 31}
	extended, err := TranslateForDevice(r, profile, 0, caps)
	if err != nil || !extended.CanDeploy || extended.MachineRecipe.ZProgram == nil {
		t.Fatalf("extended compilation: %+v, %v", extended, err)
	}
	p := extended.MachineRecipe.ZProgram
	if !p.IsBeer || p.UsePicoPakMode || p.Steps[0].Name != r.Steps[0].Name || p.Steps[1].Name != r.Steps[1].Name {
		t.Fatalf("extended labels or setup: %+v", p)
	}
	for i, step := range p.Steps {
		original := legacy.MachineRecipe.Steps[i]
		var degrees float64
		if json.Unmarshal(step.Temp, &degrees) != nil || degrees != float64(original.TargetF-32)/1.8 || *step.Time != original.Minutes*60 || *step.Location != original.Location || *step.Drain != original.DrainMinutes*60 || step.Type != 1 {
			t.Fatalf("step %d brewing instructions changed: %+v -> %+v", i, original, step)
		}
	}
	if _, err = NativeJSON(*extended.MachineRecipe); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(r)
	if string(after) != string(before) {
		t.Fatal("canonical recipe was modified")
	}
	// Writing a 100 C request in the bounded Program Maker format would
	// change the native boil adjustment. Keep its original wire format.
	r.Steps[1].TargetC = 100
	high, err := TranslateForDevice(r, profile, 0, caps)
	if err != nil || !high.CanDeploy || high.MachineRecipe.ZProgram != nil || high.MachineRecipe.Steps[1].TargetF != 212 {
		t.Fatalf("out-of-range Program Maker conversion: %+v, %v", high, err)
	}
}

func TestZProgramLibraryAndOEMImportLabelLimits(t *testing.T) {
	name := "Single Step Infusion Mash"
	p := domain.ZProgram{Name: "Stock test", IsBeer: true, Steps: []domain.ZProgramStep{{Name: name, Type: 2}}}
	raw, _ := json.Marshal(p)
	if _, err := Import(raw, "json"); err == nil {
		t.Fatal("raw OEM Program Maker import exceeded the source format's limit")
	}
	r := domain.Recipe{Kind: "native-program", SourceModel: "z", ID: "long-z", Name: p.Name, NativeProgram: &domain.MachineRecipe{ID: "long-z", Name: p.Name, ZProgram: &p}}
	if err := Validate(r); err != nil {
		t.Fatal("standalone library rejected supported label:", err)
	}
	if _, err := NativeJSON(*r.NativeProgram); err != nil {
		t.Fatal("standalone JSON rejected extended label:", err)
	}
	if _, err := Export(r, "z-program"); err == nil {
		t.Fatal("stock export emitted an out-of-range native label")
	}
}
