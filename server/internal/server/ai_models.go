package server

import (
	"errors"
	"net/http"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

type aiModelsInput struct {
	Provider string `json:"provider"`
	AuthMode string `json:"auth_mode"`
	APIKey   string `json:"api_key,omitempty"`
	BaseURL  string `json:"base_url,omitempty"`
}

type aiModelList struct {
	Provider string     `json:"provider"`
	AuthMode string     `json:"auth_mode"`
	Source   string     `json:"source"`
	Models   []ai.Model `json:"models"`
}

// Model discovery is available before enabling the assistant or selecting a
// model. A supplied key is used for this request only; saving settings remains
// an explicit, separate action so a failed connection cannot replace it.
func (s *Server) aiModels(w http.ResponseWriter, r *http.Request) {
	in := aiModelsInput{Provider: r.URL.Query().Get("provider"), AuthMode: r.URL.Query().Get("auth_mode")}
	if r.Method == http.MethodPost {
		in = aiModelsInput{}
		if !s.decode(w, r, &in) {
			return
		}
	} else if in.Provider == "" {
		cfg := ai.Config{Provider: "openai"}
		s.configMu.Lock()
		_, err := s.db.Get("config", "ai", &cfg)
		s.configMu.Unlock()
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.internal(w, err)
			return
		}
		in.Provider = cfg.Provider
		if in.AuthMode == "" {
			in.AuthMode = cfg.AuthMode
		}
	}
	if !validAIProvider(in.Provider) {
		s.fail(w, http.StatusBadRequest, "provider", "Choose OpenAI, Anthropic, Google Gemini, or a local or compatible server")
		return
	}
	in.AuthMode = ai.NormalizeAuthMode(in.AuthMode)
	if !validAIAuthMode(in.Provider, in.AuthMode) {
		s.fail(w, 400, "auth_mode", "Choose a connection method supported by this provider")
		return
	}
	if in.AuthMode == ai.AuthSubscription {
		if in.APIKey != "" {
			s.fail(w, 400, "auth_mode", "API keys cannot be supplied in subscription mode")
			return
		}
		models, err := s.subscriptionModels(r.Context(), in.Provider)
		if err != nil {
			s.fail(w, http.StatusBadGateway, "ai_subscription", err.Error())
			return
		}
		source := "subscription"
		if in.Provider == "anthropic" {
			source = "subscription-aliases"
		}
		s.json(w, http.StatusOK, aiModelList{Provider: in.Provider, AuthMode: in.AuthMode, Source: source, Models: models})
		return
	}
	if invalidProviderKey(in.APIKey) {
		s.fail(w, http.StatusBadRequest, "config", "Invalid provider API key")
		return
	}
	if in.Provider == ai.ProviderLocal {
		s.localModels(w, r, in)
		return
	}
	key := in.APIKey
	if key == "" {
		s.configMu.Lock()
		stored, err := s.readSecret("ai:" + in.Provider)
		s.configMu.Unlock()
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.internal(w, err)
			return
		}
		key = stored
	}
	if key == "" {
		s.fail(w, http.StatusConflict, "ai_key_missing", "Enter an API key for this provider to load its models")
		return
	}
	models, err := s.aiClient.ListModels(r.Context(), in.Provider, key)
	if err != nil {
		// Upstream authentication failures are not Hub session failures. The
		// provider client returns bounded messages without credentials/bodies.
		s.fail(w, http.StatusBadGateway, "ai_provider", err.Error())
		return
	}
	s.json(w, http.StatusOK, aiModelList{Provider: in.Provider, AuthMode: in.AuthMode, Source: "api", Models: models})
}

// A saved key is sent only to the address it was saved with.
func (s *Server) localModels(w http.ResponseWriter, r *http.Request, in aiModelsInput) {
	var cfg ai.Config
	var saved string
	s.configMu.Lock()
	_, err := s.db.Get("config", "ai", &cfg)
	if err == nil || errors.Is(err, store.ErrNotFound) {
		saved, err = s.readSecret("ai:" + ai.ProviderLocal)
	}
	s.configMu.Unlock()
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(w, err)
		return
	}
	if in.BaseURL == "" {
		in.BaseURL = cfg.BaseURL
	}
	base, err := ai.LocalURL(in.BaseURL)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "base_url", safeMessage(err.Error()))
		return
	}
	key := in.APIKey
	if key == "" && base == cfg.BaseURL {
		key = saved
	}
	models, err := s.aiClient.ListLocalModels(r.Context(), base, key)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "ai_provider", err.Error())
		return
	}
	s.json(w, http.StatusOK, aiModelList{Provider: in.Provider, AuthMode: in.AuthMode, Source: "api", Models: models})
}
