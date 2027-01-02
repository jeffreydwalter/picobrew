package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// ProviderLocal is a server the owner chooses, such as Ollama or LM Studio,
// that accepts OpenAI-style chat requests. Its key is optional.
const ProviderLocal = "local"

const (
	localTimeout = 5 * time.Minute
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

var errLocalTimeout = errors.New("the local model took too long to answer; try again, or choose a smaller model in Settings")

type localStatusError int

func (status localStatusError) Error() string {
	return fmt.Sprintf("your server returned HTTP %d; check its address, API key, model and context length", int(status))
}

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

func (c *Client) callLocal(ctx context.Context, method, endpoint, key string, body []byte, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the request to your server could not be created")
	}
	r.Header.Set("Accept", "application/json")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{Transport: localTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	failed := func(fallback string) error {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errLocalTimeout
		}
		return errors.New(fallback)
	}
	resp, err := client.Do(r)
	if err != nil {
		return nil, failed("the Hub could not reach this server; check the address, that the server is running, and that it accepts connections from other computers")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, localStatusError(resp.StatusCode)
	}
	p, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return nil, failed("the response from your server was incomplete")
	}
	if len(p) > 1<<20 {
		return nil, errors.New("the response from your server exceeded the size limit")
	}
	return p, nil
}

// ListLocalModels reads the models installed on an owner's server. It does not
// save the address or key, or run a model.
func (c *Client) ListLocalModels(ctx context.Context, address, key string) ([]Model, error) {
	base, err := LocalURL(address)
	if err != nil {
		return nil, err
	}
	p, err := c.callLocal(ctx, http.MethodGet, base+"/models", key, nil, modelListTimeout)
	if errors.Is(err, errLocalTimeout) {
		return nil, errors.New("loading models from your server timed out; try again")
	}
	if err != nil {
		return nil, err
	}
	// Ollama returns null when no model is installed.
	var page struct {
		Object string        `json:"object"`
		Data   []listedModel `json:"data"`
	}
	if json.Unmarshal(p, &page) != nil || (page.Object == "" && page.Data == nil) {
		return nil, errors.New("your server did not return a model list; check that its address ends in /v1")
	}
	// Some servers use file names, which can contain spaces.
	models := make([]Model, 0, len(page.Data))
	seen := map[string]bool{}
	for _, item := range page.Data {
		if item.ID == "" || len(item.ID) > 512 || strings.ContainsFunc(item.ID, unicode.IsControl) {
			return nil, errors.New("your server returned an invalid model identifier")
		}
		if !seen[item.ID] {
			models = append(models, Model{ID: item.ID, Name: item.ID})
			seen[item.ID] = true
		}
	}
	sort.Slice(models, func(i, j int) bool { return strings.ToLower(models[i].ID) < strings.ToLower(models[j].ID) })
	return models, nil
}

func (c *Client) assistLocal(ctx context.Context, cfg Config, key string, input Request, user string) (Result, error) {
	base, err := LocalURL(cfg.BaseURL)
	if err != nil {
		return Result{}, err
	}
	system := systemPrompt
	// Local servers don't all accept max_completion_tokens.
	payload := map[string]any{"model": cfg.Model, "max_tokens": localMaxTokens}
	if input.Mode == "recipe" {
		system += localRecipeHelp
		payload["response_format"] = localRecipeFormat
	}
	payload["messages"] = []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}}
	body, _ := json.Marshal(payload)
	p, err := c.callLocal(ctx, http.MethodPost, base+"/chat/completions", key, body, localTimeout)
	if input.Mode == "recipe" && errors.Is(err, localStatusError(http.StatusBadRequest)) {
		return Result{}, errors.New("your server refused the recipe request; recipe drafts need JSON schema output and a context length of at least 32,000 tokens")
	}
	if err != nil {
		return Result{}, err
	}
	var wire struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(p, &wire) != nil || len(wire.Choices) == 0 {
		return Result{}, errors.New("your server returned an invalid response")
	}
	if wire.Choices[0].FinishReason == "length" {
		return Result{}, errors.New("the local model ran out of room before it finished; try again, or use another model")
	}
	return parseResult(localAnswer(wire.Choices[0].Message.Content, input.Mode), input.Mode, "Uses your local or compatible model server.")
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
