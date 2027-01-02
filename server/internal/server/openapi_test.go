package server

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

func TestOpenAPICatalogMatchesEveryRegisteredAPIRoute(t *testing.T) {
	s := &Server{}
	router := s.routes().(chi.Routes)
	actual := map[string]bool{}
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/api/v1/") {
			// Chi captures nested asset directories with a wildcard; OpenAPI
			// represents that same argument as a named path parameter.
			route = strings.Replace(route, "/catalog/assets/*", "/catalog/assets/{asset_path}", 1)
			actual[method+" "+strings.TrimPrefix(route, "/api/v1")] = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	document := openAPIDocument()
	documented := map[string]bool{}
	for path, item := range document["paths"].(map[string]any) {
		for method := range item.(map[string]any) {
			documented[strings.ToUpper(method)+" "+path] = true
		}
	}
	var missing, extra []string
	for route := range actual {
		if !documented[route] {
			missing = append(missing, route)
		}
	}
	for route := range documented {
		if !actual[route] {
			extra = append(extra, route)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("API catalog differs from router\nmissing: %v\nextra: %v", missing, extra)
	}
}

func TestOpenAPIFirmwarePackageTransportAndInstallationBoundary(t *testing.T) {
	doc := openAPIDocument()
	paths := doc["paths"].(map[string]any)
	schemas := doc["components"].(schemaMap)["schemas"].(schemaMap)
	upload := paths["/firmware/packages"].(map[string]any)["post"].(map[string]any)
	request := upload["requestBody"].(schemaMap)
	content := request["content"].(schemaMap)
	if request["required"] != true || content["multipart/form-data"] == nil || content["application/json"] != nil {
		t.Fatal("firmware upload is not documented as a required multipart file")
	}
	file := schemas["FirmwareUploadInput"].(schemaMap)["properties"].(schemaMap)["file"].(schemaMap)
	if file["format"] != "binary" {
		t.Fatal("firmware upload file is not binary")
	}
	security := upload["security"].([]any)[0].(map[string]any)
	if _, ok := security["session"]; !ok {
		t.Fatal("firmware upload lacks owner authentication")
	}
	if _, ok := security["csrf"]; !ok {
		t.Fatal("firmware upload lacks CSRF protection")
	}
	for _, code := range []string{"200", "201", "400", "401", "403", "409", "413", "415"} {
		if upload["responses"].(schemaMap)[code] == nil {
			t.Fatalf("firmware upload lacks response %s", code)
		}
	}
	download := paths["/firmware/packages/{packageID}/download"].(map[string]any)["get"].(map[string]any)
	if download["responses"].(schemaMap)["200"].(schemaMap)["content"].(schemaMap)["application/zip"] == nil {
		t.Fatal("firmware download is not documented as a ZIP")
	}
	if params := download["parameters"].([]any); len(params) != 1 || params[0].(schemaMap)["name"] != "packageID" {
		t.Fatal("firmware package identity path parameter is missing")
	}
	importProps := schemas["FirmwareImportInput"].(schemaMap)["properties"].(schemaMap)
	if importProps["repository"] == nil || importProps["commit"] == nil || importProps["model"] == nil || importProps["url"] != nil {
		t.Fatal("GitHub import must use repository, pinned commit and model rather than arbitrary URLs")
	}
	if _, exists := schemas["FirmwareCandidate"].(schemaMap)["properties"].(schemaMap)["validation"]; exists {
		t.Fatal("GitHub discovery claims package validation before download")
	}
	installed := schemas["MachineFirmware"].(schemaMap)["properties"].(schemaMap)["install_supported"].(schemaMap)
	if installed["type"] != "boolean" || installed["enum"] != nil {
		t.Fatal("package management claims network installation support")
	}
}

func TestOpenAPIResponseStatusesAndQueries(t *testing.T) {
	paths := openAPIDocument()["paths"].(map[string]any)
	for _, test := range []struct {
		method, path string
		codes        []string
	}{
		{"post", "/devices", []string{"201", "400", "401", "403", "413", "415"}},
		{"post", "/recipes", []string{"201"}},
		{"post", "/recipes/import", []string{"201"}},
		{"post", "/devices/{id}/commands", []string{"200", "202", "409", "502"}},
		{"post", "/telemetry", []string{"202", "403"}},
		{"post", "/auth/logout", []string{"204"}},
		{"delete", "/recipes/{id}", []string{"204"}},
		{"delete", "/devices/{id}/recipes/{recipe_id}", []string{"204"}},
		{"put", "/stock-z-sync/{machine}/firmware", []string{"200", "400", "401", "403", "404", "409", "422", "502"}},
		{"delete", "/stock-z-sync/{machine}/firmware", []string{"200", "401", "403", "404"}},
		{"get", "/stock-z-firmware-images", []string{"200", "401"}},
		{"put", "/stock-z-firmware-images/{version}", []string{"200", "401", "403", "404", "502"}},
		{"get", "/stock-z-firmware-images/{version}/download", []string{"200", "401", "404", "409"}},
		{"put", "/profiles/{id}", []string{"200", "422"}},
		{"post", "/ai/assist", []string{"409", "429", "502"}},
		{"get", "/ai/models", []string{"200", "400", "401", "403", "409", "502"}},
		{"post", "/ai/models", []string{"200", "400", "401", "403", "409", "413", "415", "502"}},
	} {
		op := paths[test.path].(map[string]any)[test.method].(map[string]any)
		responses := op["responses"].(schemaMap)
		for _, code := range test.codes {
			if _, ok := responses[code]; !ok {
				t.Errorf("%s %s lacks status %s", test.method, test.path, code)
			}
		}
		if response, ok := responses["204"].(schemaMap); ok {
			if _, body := response["content"]; body {
				t.Fatal("204 response advertises a body")
			}
		}
	}
	for path, name := range map[string]string{"/ai/advice": "device_id", "/ai/models": "provider", "/shopping-list": "recipes", "/recipes/{id}/export": "format", "/brews/{id}/export": "format"} {
		params := paths[path].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
		found := false
		for _, value := range params {
			p := value.(schemaMap)
			if p["name"] == name && p["in"] == "query" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s lacks query %s", path, name)
		}
	}
	params := paths["/devices/{id}/recipes/{recipe_id}"].(map[string]any)["delete"].(map[string]any)["parameters"].([]any)
	if len(params) != 2 || params[0].(schemaMap)["name"] != "id" || params[1].(schemaMap)["name"] != "recipe_id" {
		t.Fatalf("nested path variables: %#v", params)
	}
}

func TestOpenAPIReferencesResolveAndExamplesStayUsable(t *testing.T) {
	document := openAPIDocument()
	bytes, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(bytes, &decoded); err != nil {
		t.Fatal(err)
	}
	schemas := decoded["components"].(map[string]any)["schemas"].(map[string]any)
	var walk func(any)
	walk = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				prefix := "#/components/schemas/"
				if !strings.HasPrefix(ref, prefix) || schemas[strings.TrimPrefix(ref, prefix)] == nil {
					t.Errorf("unresolved schema %q", ref)
				}
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(decoded)
	for _, name := range []string{"DeviceView", "Recipe", "Ingredient", "MachineRecipe", "Profile", "Adapted", "Sample", "BrewDetail", "Error", "adviceRecord", "aiModelList", "Model", "AIModelsInput"} {
		if schemas[name] == nil {
			t.Errorf("missing domain schema %s", name)
		}
	}
	detail := schemas["BrewDetail"].(map[string]any)["properties"].(map[string]any)
	if detail["notes"] == nil || detail["samples"] == nil || detail["device_id"] == nil {
		t.Fatal("embedded brew fields not flattened")
	}
	paths := decoded["paths"].(map[string]any)
	for _, test := range []struct{ path, method string }{{"/recipes", "post"}, {"/recipes/{id}", "put"}} {
		example := paths[test.path].(map[string]any)[test.method].(map[string]any)["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["example"]
		data, _ := json.Marshal(example)
		var r domain.Recipe
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		if err := recipe.Validate(r); err != nil {
			t.Fatalf("%s example is invalid: %v", test.path, err)
		}
	}
	request := paths["/recipes/import"].(map[string]any)["post"].(map[string]any)["requestBody"].(map[string]any)
	example := request["content"].(map[string]any)["application/json"].(map[string]any)["example"].(map[string]any)
	if _, err := recipe.Import([]byte(example["data"].(string)), example["format"].(string)); err != nil {
		t.Fatalf("import example is unusable: %v", err)
	}
}

func TestOpenAPIModelDiscoveryDescribesSavedAndUnsavedCredentials(t *testing.T) {
	p, err := json.Marshal(openAPIDocument())
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(p, &document); err != nil {
		t.Fatal(err)
	}
	paths := document["paths"].(map[string]any)
	schemas := document["components"].(map[string]any)["schemas"].(map[string]any)
	item := paths["/ai/models"].(map[string]any)
	for _, method := range []string{"get", "post"} {
		op := item[method].(map[string]any)
		security := op["security"].([]any)[0].(map[string]any)
		if _, ok := security["session"]; !ok {
			t.Errorf("%s model discovery does not require owner authentication", method)
		}
		_, csrf := security["csrf"]
		if csrf != (method == "post") {
			t.Errorf("%s model discovery has incorrect CSRF requirements", method)
		}
		responses := op["responses"].(map[string]any)
		success := responses["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
		if success["$ref"] != "#/components/schemas/aiModelList" {
			t.Errorf("%s advertises wrong model response: %v", method, success)
		}
	}
	get := item["get"].(map[string]any)
	if _, hasBody := get["requestBody"]; hasBody {
		t.Fatal("GET model discovery asks for a request body")
	}
	params := get["parameters"].([]any)
	if len(params) != 2 {
		t.Fatalf("GET discovery query parameters: %v", params)
	}
	provider := params[0].(map[string]any)
	if provider["name"] != "provider" || provider["in"] != "query" || provider["required"] != false || !reflect.DeepEqual(provider["schema"].(map[string]any)["enum"], []any{"openai", "anthropic", "gemini", "local"}) {
		t.Fatalf("provider query does not match routing: %v", provider)
	}
	authMode := params[1].(map[string]any)
	if authMode["name"] != "auth_mode" || !reflect.DeepEqual(authMode["schema"].(map[string]any)["enum"], []any{"api_key", "subscription"}) {
		t.Fatalf("authentication-mode query does not match routing: %v", authMode)
	}
	post := item["post"].(map[string]any)
	if params, ok := post["parameters"].([]any); ok && len(params) != 0 {
		t.Fatalf("POST discovery advertises unused query parameters: %v", params)
	}
	request := post["requestBody"].(map[string]any)
	if request["required"] != true || request["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)["$ref"] != "#/components/schemas/AIModelsInput" {
		t.Fatalf("POST model discovery does not describe its JSON input: %v", request)
	}
	input := schemas["AIModelsInput"].(map[string]any)
	if !reflect.DeepEqual(input["required"], []any{"provider"}) || input["additionalProperties"] != false {
		t.Fatalf("discovery input should require provider but allow an omitted key: %v", input)
	}
	key := input["properties"].(map[string]any)["api_key"].(map[string]any)
	if key["writeOnly"] != true || key["maxLength"] != float64(1024) {
		t.Fatalf("credential bounds or secrecy missing: %v", key)
	}
	models := schemas["aiModelList"].(map[string]any)["properties"].(map[string]any)["models"].(map[string]any)
	if models["type"] != "array" || models["items"].(map[string]any)["$ref"] != "#/components/schemas/Model" {
		t.Fatalf("discovered model array mismatch: %v", models)
	}
	modelProps := schemas["Model"].(map[string]any)["properties"].(map[string]any)
	if len(modelProps) != 2 || modelProps["id"] == nil || modelProps["name"] == nil {
		t.Fatalf("unexpected model fields: %v", modelProps)
	}
	modelID := schemas["AISettingsInput"].(map[string]any)["properties"].(map[string]any)["model"].(map[string]any)
	if modelID["maxLength"] != float64(512) {
		t.Fatalf("model setting length does not cover discovered IDs: %v", modelID)
	}
}

func TestOpenAPISecurityAndNonJSONResponses(t *testing.T) {
	paths := openAPIDocument()["paths"].(map[string]any)
	for _, path := range []string{"/auth/setup", "/auth/login", "/telemetry"} {
		op := paths[path].(map[string]any)["post"].(map[string]any)
		if len(op["security"].([]any)) != 0 {
			t.Fatalf("public endpoint %s requires a session", path)
		}
	}
	mutation := paths["/devices/{id}/commands"].(map[string]any)["post"].(map[string]any)
	security := mutation["security"].([]any)[0].(map[string]any)
	if _, ok := security["session"]; !ok {
		t.Fatal("session scheme absent")
	}
	if _, ok := security["csrf"]; !ok {
		t.Fatal("CSRF scheme absent")
	}
	for path, media := range map[string]string{"/events": "text/event-stream", "/backup": "application/zip", "/brews/{id}/export": "text/csv", "/recipes/{id}/export": "application/xml"} {
		response := paths[path].(map[string]any)["get"].(map[string]any)["responses"].(schemaMap)["200"].(schemaMap)
		if response["content"].(schemaMap)[media] == nil {
			t.Errorf("%s lacks %s", path, media)
		}
	}
	// UI examples keep the established shape while no-body actions stay optional.
	body := paths["/auth/logout"].(map[string]any)["post"].(map[string]any)["requestBody"].(map[string]any)
	if !reflect.DeepEqual(body["required"], false) {
		t.Fatal("logout incorrectly requires JSON")
	}
}

func TestOpenAPIStockBrewerReviewAndReceipts(t *testing.T) {
	doc := openAPIDocument()
	schemas := doc["components"].(schemaMap)["schemas"].(schemaMap)
	paths := doc["paths"].(schemaMap)
	for _, tc := range []struct {
		path, request string
		codes         []string
	}{
		{"/stock-picos", "StockPicoInput", []string{"201", "400", "409", "422"}},
		{"/stock-picos/{machine}/recipes", "StockPicoMenuInput", []string{"200", "404", "409", "422"}},
		{"/stock-z-sync", "StockZSyncInput", []string{"200", "201", "400", "409", "422"}},
		{"/stock-z-sync/{machine}/recipes", "StockZSyncMenuInput", []string{"200", "404", "409", "422"}},
		{"/stock-z-programs", "StockZRegistrationInput", []string{"200", "201", "409", "422", "502"}},
		{"/stock-z-programs/{machine}/recipes", "StockZRecipeInput", []string{"200", "409", "422", "502"}},
		{"/stock-z-programs/{machine}/group-offers", "StockZOfferInput", []string{"200", "404", "409", "422"}},
	} {
		op := paths[tc.path].(schemaMap)["post"].(schemaMap)
		request := op["requestBody"].(schemaMap)
		schema := request["content"].(schemaMap)["application/json"].(schemaMap)["schema"].(schemaMap)
		if request["required"] != true || schema["$ref"] != schemaRef(tc.request)["$ref"] {
			t.Errorf("POST %s request schema: %v", tc.path, request)
		}
		for _, code := range tc.codes {
			if op["responses"].(schemaMap)[code] == nil {
				t.Errorf("POST %s missing response %s", tc.path, code)
			}
		}
	}
	for _, tc := range []struct {
		name     string
		required []string
	}{
		{"StockPicoMenuInput", []string{"recipes", "publish", "review_hash"}},
		{"StockZSyncMenuInput", []string{"recipes", "publish", "review_hash"}},
		{"StockZRecipeInput", []string{"recipe_id", "revision", "confirm_replace", "program_hash", "review_hash"}},
		{"StockZRecipeResult", []string{"status", "program_name", "step_count", "program_hash", "review_hash", "transfer_id"}},
	} {
		branches := schemas[tc.name].(schemaMap)["oneOf"].([]any)
		if len(branches) != 2 || !reflect.DeepEqual(branches[1].(schemaMap)["required"], tc.required) {
			t.Errorf("%s confirmation contract: %v", tc.name, branches)
		}
	}
	offer := schemas["StockZOfferInput"].(schemaMap)
	if !reflect.DeepEqual(offer["required"], []string{"transfer_id", "group_id", "group_revision"}) || offer["properties"].(schemaMap)["recipe_id"] != nil {
		t.Fatal("group offers must use the transfer receipt and current group revision", offer)
	}
	synced := schemas["stockZSyncSummary"].(schemaMap)["properties"].(schemaMap)
	for _, name := range []string{"uid", "last_seen", "firmware", "boiler_type", "name", "items"} {
		if synced[name] == nil {
			t.Errorf("stock Z sync summary omits %s", name)
		}
	}
	update := paths["/stock-z-sync/{machine}/firmware"].(schemaMap)["put"].(schemaMap)
	updateRequest := update["requestBody"].(schemaMap)["content"].(schemaMap)["application/json"].(schemaMap)["schema"].(schemaMap)
	if updateRequest["$ref"] != schemaRef("StockZSyncFirmwareInput")["$ref"] ||
		!reflect.DeepEqual(schemas["StockZSyncFirmwareInput"].(schemaMap)["required"], []string{"uid", "from_version", "to_version", "confirm_idle"}) {
		t.Fatal("stock Z firmware update must name the versions and confirm the intended idle module")
	}
	archive := paths["/stock-z-firmware-images/{version}"].(schemaMap)["put"].(schemaMap)
	if archive["requestBody"] != nil {
		t.Fatal("archiving a known OEM application must not take a URL, file or device identifier")
	}
	download := paths["/stock-z-firmware-images/{version}/download"].(schemaMap)["get"].(schemaMap)
	content := download["responses"].(schemaMap)["200"].(schemaMap)["content"].(schemaMap)
	if len(content) != 1 || content["application/octet-stream"].(schemaMap)["schema"].(schemaMap)["format"] != "binary" {
		t.Fatal("factory Z application download is a binary image")
	}
	respond := paths["/devices/{id}/brew-invite/{invite}/respond"].(schemaMap)["post"].(schemaMap)
	reply := respond["requestBody"].(schemaMap)["content"].(schemaMap)["application/json"].(schemaMap)["schema"].(schemaMap)
	if reply["properties"].(schemaMap)["confirm_replace"] == nil || schemas["brewInvite"].(schemaMap)["properties"].(schemaMap)["stock_z_review"] == nil {
		t.Fatal("stock Z invite must expose replacement review and confirmation")
	}
}
