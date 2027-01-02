package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Model is an account-visible provider model. Listing a model does not establish
// that it supports the assistant's chat endpoint or that inference is enabled.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

const (
	modelListTimeout    = 20 * time.Second
	modelListMaxPage    = 1 << 20
	modelListMaxBytes   = 8 << 20
	modelListMaxPages   = 100
	modelListMaxResults = 10000
)

type modelPage struct {
	Object  string          `json:"object"`
	Data    json.RawMessage `json:"data"`
	HasMore *bool           `json:"has_more"`
	LastID  string          `json:"last_id"`
	Models  *[]struct {
		Name        string   `json:"name"`
		DisplayName string   `json:"displayName"`
		Methods     []string `json:"supportedGenerationMethods"`
	} `json:"models"`
	NextPageToken string `json:"nextPageToken"`
}

type listedModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

func validProviderKey(key string) bool {
	return strings.TrimSpace(key) != "" && len(key) <= 1024 && !strings.ContainsAny(key, "\r\n")
}

// Return the normalized page, number of entries charged to the size limit,
// and opaque cursor. Google also returns models for embeddings and other APIs.
func (p *modelPage) entries(provider string) ([]listedModel, int, string, error) {
	if provider == "gemini" {
		if p.Models == nil {
			return nil, 0, "", errors.New("Gemini returned an invalid model list")
		}
		entries := make([]listedModel, 0, len(*p.Models))
		for _, m := range *p.Models {
			if !slices.Contains(m.Methods, "generateContent") {
				continue
			}
			id, ok := strings.CutPrefix(m.Name, "models/")
			if !ok || !ValidGeminiModelID(id) {
				return nil, 0, "", errors.New("Gemini returned an invalid model identifier")
			}
			entries = append(entries, listedModel{id, m.DisplayName})
		}
		return entries, len(*p.Models), p.NextPageToken, nil
	}
	// Some compatible servers explicitly return data:null for an empty list.
	if provider == ProviderLocal && p.Object == "list" && string(p.Data) == "null" {
		return nil, 0, "", nil
	}
	var items []listedModel
	if err := json.Unmarshal(p.Data, &items); err != nil || items == nil || (provider == "anthropic" && p.HasMore == nil) {
		return nil, 0, "", errors.New("the provider returned an invalid model list")
	}
	var cursor string
	if provider == "anthropic" && *p.HasMore {
		cursor = p.LastID
		if len(items) == 0 || cursor == "" || len(cursor) > 512 || cursor != items[len(items)-1].ID {
			return nil, 0, "", errors.New("the provider returned invalid model pagination")
		}
	}
	return items, len(items), cursor, nil
}

// ListModels reads the provider's live catalogue using only the supplied key.
// It never saves configuration, invokes a model or follows a provider redirect.
// Google and Anthropic return paginated catalogs. Google identifies models
// compatible with generateContent in each entry's supported methods.
func (c *Client) ListModels(ctx context.Context, provider, key string) ([]Model, error) {
	endpoint := c.OpenAIModelsURL
	switch provider {
	case "openai":
	case "anthropic":
		endpoint = c.AnthropicModelsURL
	case "gemini":
		endpoint = c.GeminiModelsURL
	default:
		return nil, errors.New("unsupported AI provider")
	}
	return c.listModelsAt(ctx, endpoint, provider, key)
}

// ListLocalModels uses the OpenAI model-list format on the owner's server.
func (c *Client) ListLocalModels(ctx context.Context, address, key string) ([]Model, error) {
	base, err := LocalURL(address)
	if err != nil {
		return nil, err
	}
	return c.listModelsAt(ctx, base+"/models", ProviderLocal, key)
}

func (c *Client) listModelsAt(ctx context.Context, endpoint, provider, key string) ([]Model, error) {
	if !(provider == ProviderLocal && key == "") && !validProviderKey(key) {
		return nil, errors.New("set a valid provider API key before loading models")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return nil, errors.New("the model discovery endpoint is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()
	boundedClient := c.apiKeyClient(provider)

	models := make([]Model, 0)
	seenModels := make(map[string]bool)
	seenCursors := make(map[string]bool)
	cursor, received, entries := "", 0, 0
	for page := 0; page < modelListMaxPages; page++ {
		if provider == "anthropic" {
			q := u.Query()
			q.Set("limit", "1000")
			q.Del("before_id")
			q.Del("after_id")
			if cursor != "" {
				q.Set("after_id", cursor)
			}
			u.RawQuery = q.Encode()
		} else if provider == "gemini" {
			q := u.Query()
			q.Set("pageSize", "1000")
			q.Del("pageToken")
			if cursor != "" {
				q.Set("pageToken", cursor)
			}
			u.RawQuery = q.Encode()
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, errors.New("the model discovery request could not be created")
		}
		r.Header.Set("Accept", "application/json")
		setAPIKey(r, provider, key)
		wire, bytesRead, err := readModelPage(&boundedClient, r)
		if err != nil {
			return nil, err
		}
		received += bytesRead
		if received > modelListMaxBytes {
			return nil, errors.New("the provider model list exceeded the total size limit")
		}
		items, count, next, err := wire.entries(provider)
		if err != nil {
			return nil, err
		}
		entries += count
		if entries > modelListMaxResults {
			return nil, errors.New("the provider model list exceeded the result limit")
		}
		for _, item := range items {
			id := strings.TrimSpace(item.ID)
			// A compatible server may use a model filename containing spaces.
			if id == "" || len(id) > 512 || strings.ContainsFunc(item.ID, unicode.IsControl) || (provider != ProviderLocal && strings.ContainsFunc(id, unicode.IsSpace)) {
				return nil, errors.New("the provider returned an invalid model identifier")
			}
			if seenModels[id] {
				continue
			}
			name := strings.TrimSpace(item.DisplayName)
			if provider == "openai" || provider == ProviderLocal || name == "" || len(name) > 512 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
				name = id
			}
			models = append(models, Model{ID: id, Name: name})
			seenModels[id] = true
		}
		if next == "" {
			sort.Slice(models, func(i, j int) bool {
				a, b := strings.ToLower(models[i].Name), strings.ToLower(models[j].Name)
				if a == b {
					return models[i].ID < models[j].ID
				}
				return a < b
			})
			return models, nil
		}
		// A malformed/repeated cursor must fail instead of publishing a partial
		// list. Build the next request ourselves; never follow a response URL.
		cursor = next
		if len(cursor) > 2048 || strings.IndexFunc(cursor, unicode.IsControl) >= 0 || seenCursors[cursor] {
			return nil, errors.New("the provider returned invalid model pagination")
		}
		seenCursors[cursor] = true
	}
	return nil, errors.New("the provider model list exceeded the page limit")
}

func readModelPage(client *http.Client, r *http.Request) (modelPage, int, error) {
	var page modelPage
	resp, err := client.Do(r)
	if err != nil {
		if errors.Is(r.Context().Err(), context.DeadlineExceeded) {
			return page, 0, errors.New("loading provider models timed out; try again")
		}
		if errors.Is(r.Context().Err(), context.Canceled) {
			return page, 0, errors.New("loading provider models was canceled")
		}
		return page, 0, errors.New("the AI provider could not be reached to load models")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return page, 0, fmt.Errorf("AI provider returned HTTP %d while loading models; check its API key and model-list permissions", resp.StatusCode)
	}
	p, err := io.ReadAll(io.LimitReader(resp.Body, modelListMaxPage+1))
	if err != nil {
		return page, 0, errors.New("the provider model list response was incomplete")
	}
	if len(p) > modelListMaxPage {
		return page, len(p), errors.New("the provider model list exceeded the page size limit")
	}
	if json.Unmarshal(p, &page) != nil {
		return page, len(p), errors.New("the provider returned an invalid model list")
	}
	return page, len(p), nil
}
