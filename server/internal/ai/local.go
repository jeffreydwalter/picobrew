package ai

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// ProviderLocal selects an owner-supplied OpenAI-compatible endpoint. Its key is optional.
const ProviderLocal = "local"

const (
	DefaultLocalTimeoutSeconds = 120
	MaxLocalTimeoutSeconds     = 1800
	// Reasoning models count their hidden reasoning against this limit.
	localMaxTokens = 16384
)

const localRecipeHelp = `

The local JSON schema requires every field. For a complete draft, set needs_water_input to false and fill both recipe and starting_water. For a water question, set needs_water_input to true, ask the question in text, and set both recipe and starting_water to null. Set unused evidence fields, unspecified boil_liters, and an unspecified source_model to null. Use null for unknown hop alpha. Give each water ingredient its actual use and minutes; use "starting keg" and 0 for the charge. Mark mash-basket grain and other mash solids with use "mash" and kettle sugars or extracts with "boil" so the Hub can check the grain absorption calculation.

When the request changes an existing recipe, preserve its batch_liters and everything else the user did not ask to change. Write the mash rests from the lowest temperature to the highest, then exactly one boil step, which comes last. Leave out heat-up, drain and chill steps because the Hub adds them. Hop additions are ingredients, never steps. Always name the yeast strain in source_yeast. Give every boil hop at least 1 minute: the Hub does not accept flameout or whirlpool additions, so use short boil times or dry-hop for late hops. Use at least one boil hop. Give each hop its usual alpha acid percentage if known. Fermentable amounts are in kilograms and hop amounts in grams: a 2.5 gallon batch usually needs 2 to 3 kg of fermentables in total and 5 to 40 g of hops per addition. Say in notes when to add spices or other extras.`

// localRecipeFormat is a JSON schema that local servers use to hold a small
// model to the recipe fields and units the Hub accepts. Models write the fields
// in this order, so each item names its kind before its amount. The Hub assigns
// locations and drains, and lowers a boil its brewer can't reach. A model that
// wants a value the schema forbids, or lacks one it requires, can write spaces
// until it runs out of room, so an unknown alpha is null. Every field is listed
// as required because some servers refuse a strict schema otherwise. A single
// root object with nullable fields covers both a draft and a water question.
// The common parser checks which fields can appear together.
var localRecipeFormat = json.RawMessage(`{"type": "json_schema", "json_schema": {"name": "hub_recipe", "strict": true, "schema": {
	"type": "object", "additionalProperties": false, "required": ["text", "needs_water_input", "starting_water", "recipe"], "properties": {
		"text": {"type": "string"},
		"needs_water_input": {"type": "boolean"},
		"starting_water": {"type": ["object", "null"], "additionalProperties": false,
			"required": ["basis", "absorption_l_per_kg", "equipment_loss_l", "source_quote"], "properties": {
			"basis": {"type": "string", "enum": ["catalog", "supplied", "measured", "reference", "fill-line"]},
			"absorption_l_per_kg": {"type": ["number", "null"]}, "equipment_loss_l": {"type": ["number", "null"]},
			"source_quote": {"type": ["string", "null"]}}},
		"recipe": {"type": ["object", "null"], "additionalProperties": false,
			"required": ["name", "style", "description", "batch_liters", "boil_liters", "source_model", "efficiency", "ingredients", "source_yeast", "steps", "tags", "notes"], "properties": {
			"name": {"type": "string"}, "style": {"type": "string"}, "description": {"type": "string"},
			"batch_liters": {"type": "number"}, "boil_liters": {"type": ["number", "null"]},
			"source_model": {"type": ["string", "null"]}, "efficiency": {"type": "number"},
			"ingredients": {"type": "array", "items": {"anyOf": [
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "amount", "unit"], "properties": {
					"name": {"type": "string"}, "kind": {"type": "string", "enum": ["fermentable"]}, "use": {"type": ["string", "null"]}, "amount": {"type": "number"}, "unit": {"type": "string", "enum": ["kg"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "minutes", "amount", "unit"], "properties": {
					"name": {"type": "string"}, "kind": {"type": "string", "enum": ["water"]}, "use": {"type": "string"}, "minutes": {"type": "integer", "minimum": 0, "maximum": 599}, "amount": {"type": "number"}, "unit": {"type": "string", "enum": ["L"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "minutes", "amount", "unit", "alpha"], "properties": {
					"name": {"type": "string"}, "kind": {"type": "string", "enum": ["hop"]}, "use": {"type": "string", "enum": ["boil"]}, "minutes": {"type": "integer", "minimum": 1, "maximum": 599}, "amount": {"type": "number"}, "unit": {"type": "string", "enum": ["g"]}, "alpha": {"type": ["number", "null"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "amount", "unit", "alpha"], "properties": {
					"name": {"type": "string"}, "kind": {"type": "string", "enum": ["hop"]}, "use": {"type": "string", "enum": ["dry-hop"]}, "amount": {"type": "number"}, "unit": {"type": "string", "enum": ["g"]}, "alpha": {"type": ["number", "null"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "amount", "unit"], "properties": {
					"name": {"type": "string"}, "kind": {"type": "string", "enum": ["yeast", "misc"]}, "use": {"type": ["string", "null"]}, "amount": {"type": "number"}, "unit": {"type": "string", "enum": ["g", "mL", "count"]}}}]}},
			"source_yeast": {"type": "string", "minLength": 1},
			"steps": {"type": "array", "items": {"type": "object", "additionalProperties": false, "required": ["name", "kind", "target_c", "minutes"], "properties": {
				"name": {"type": "string"}, "kind": {"type": "string", "enum": ["mash", "boil"]}, "target_c": {"type": "number"}, "minutes": {"type": "integer", "minimum": 1, "maximum": 599}}}},
			"tags": {"type": "array", "items": {"type": "string"}}, "notes": {"type": "string"}}}}}}}`)

var errLocalTimeout = errors.New("the local model took too long to answer; increase the answer timeout in Settings or choose a smaller model")

// LocalURL checks a server address and returns its API root without a trailing
// slash. An address without a path gets the usual /v1.
func LocalURL(address string) (string, error) {
	invalid := errors.New("enter a server address such as http://192.168.1.20:11434/v1")
	address = strings.TrimSpace(address)
	if len(address) > 512 || strings.ContainsAny(address, "?#") {
		return "", invalid
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", invalid
	}
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), ""
	if u.Path == "" {
		u.Path = "/v1"
	}
	return u.String(), nil
}

// Local servers may be on this computer. Link-local addresses are refused
// because cloud hosts serve their own credentials there.
func localDial(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return errors.New("address not allowed")
	}
	return nil
}

var localTransport = &http.Transport{
	DialContext:         (&net.Dialer{Timeout: 10 * time.Second, Control: localDial}).DialContext,
	TLSHandshakeTimeout: 10 * time.Second,
	IdleConnTimeout:     90 * time.Second,
}

// Some servers leave the model's reasoning in the answer, and some leave only
// its closing tag.
var localReasoning = regexp.MustCompile(`(?is)^.*</(?:think|thinking|thought)>|^\s*<(?:think|thinking|thought)>.*$`)

// localAnswer removes reasoning and locates a recipe or water question when
// a local model adds prose around its JSON.
func localAnswer(text, mode string) string {
	text = strings.TrimSpace(localReasoning.ReplaceAllString(text, ""))
	if mode != "recipe" {
		return text
	}
	for i := range text {
		if text[i] != '{' {
			continue
		}
		var draft struct {
			Recipe          json.RawMessage `json:"recipe"`
			NeedsWaterInput bool            `json:"needs_water_input"`
		}
		decoder := json.NewDecoder(strings.NewReader(text[i:]))
		if decoder.Decode(&draft) == nil && (len(draft.Recipe) > 0 || draft.NeedsWaterInput) {
			return text[i : i+int(decoder.InputOffset())]
		}
	}
	return text
}
