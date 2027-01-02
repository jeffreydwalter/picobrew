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

const localRecipeHelp = ` When the request changes an existing recipe, keep its batch_liters and everything else the user did not ask to change. Write the mash rests from the lowest temperature to the highest, then exactly one boil step, which comes last. Leave out heat-up, drain and chill steps because the Hub adds them. Hop additions are ingredients, never steps. Always name the yeast strain in source_yeast. Give every boil hop at least 1 minute: the Hub does not accept flameout or whirlpool additions, so use short boil times or dry-hop for late hops. Use at least one boil hop. Give each hop its usual alpha acid percentage, never 0. Fermentable amounts are in kilograms and hop amounts in grams: a 2.5 gallon batch usually needs 2 to 3 kg of fermentables in total and 5 to 40 g of hops per addition. Say in notes when to add spices or other extras.`

// localRecipeFormat is a JSON schema that local servers use to hold a small
// model to the recipe fields and units the Hub accepts. Models write the fields
// in this order, so each item names its kind before its amount. The Hub assigns
// locations and drains, and lowers a boil its brewer can't reach. A model that
// wants a value the schema forbids, or lacks one it requires, can write spaces
// until it runs out of room, so an unknown alpha is null. Every field is listed
// as required because some servers refuse a strict schema otherwise. Minutes
// have a maximum because a model can also repeat a digit without end.
var localRecipeFormat = json.RawMessage(`{"type": "json_schema", "json_schema": {"name": "hub_recipe", "strict": true, "schema": {
	"type": "object", "additionalProperties": false, "required": ["text", "recipe"], "properties": {
		"text": {"type": "string"},
		"recipe": {"type": "object", "additionalProperties": false,
			"required": ["name", "style", "description", "batch_liters", "efficiency", "ingredients", "source_yeast", "steps", "tags", "notes"], "properties": {
			"name": {"type": "string"}, "style": {"type": "string"}, "description": {"type": "string"},
			"batch_liters": {"type": "number"}, "efficiency": {"type": "number"},
			"ingredients": {"type": "array", "items": {"anyOf": [
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "amount", "unit"], "properties": {
					"name": {"type": "string"}, "kind": {"enum": ["fermentable"]}, "amount": {"type": "number"}, "unit": {"enum": ["kg"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "amount", "unit"], "properties": {
					"name": {"type": "string"}, "kind": {"enum": ["water"]}, "use": {"enum": ["starting keg"]}, "amount": {"type": "number"}, "unit": {"enum": ["L"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "minutes", "amount", "unit", "alpha"], "properties": {
					"name": {"type": "string"}, "kind": {"enum": ["hop"]}, "use": {"enum": ["boil"]}, "minutes": {"type": "integer", "minimum": 1, "maximum": 599}, "amount": {"type": "number"}, "unit": {"enum": ["g"]}, "alpha": {"type": ["number", "null"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "use", "amount", "unit", "alpha"], "properties": {
					"name": {"type": "string"}, "kind": {"enum": ["hop"]}, "use": {"enum": ["dry-hop"]}, "amount": {"type": "number"}, "unit": {"enum": ["g"]}, "alpha": {"type": ["number", "null"]}}},
				{"type": "object", "additionalProperties": false, "required": ["name", "kind", "amount", "unit"], "properties": {
					"name": {"type": "string"}, "kind": {"enum": ["yeast", "misc"]}, "amount": {"type": "number"}, "unit": {"enum": ["g", "mL", "count"]}}}]}},
			"source_yeast": {"type": "string", "minLength": 1},
			"steps": {"type": "array", "items": {"type": "object", "additionalProperties": false, "required": ["name", "kind", "target_c", "minutes"], "properties": {
				"name": {"type": "string"}, "kind": {"enum": ["mash", "boil"]}, "target_c": {"type": "number"}, "minutes": {"type": "integer", "minimum": 1, "maximum": 599}}}},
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

// localAnswer removes reasoning, and any words a small model puts around a
// recipe.
func localAnswer(text, mode string) string {
	text = strings.TrimSpace(localReasoning.ReplaceAllString(text, ""))
	if mode != "recipe" {
		return text
	}
	for i := range text {
		var draft struct {
			Recipe json.RawMessage `json:"recipe"`
		}
		decoder := json.NewDecoder(strings.NewReader(text[i:]))
		if text[i] == '{' && decoder.Decode(&draft) == nil && len(draft.Recipe) > 0 {
			return text[i : i+int(decoder.InputOffset())]
		}
	}
	return text
}
