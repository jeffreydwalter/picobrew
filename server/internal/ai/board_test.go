package ai

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBoardModeUsesTheDesignInstructionsOnEveryConnection(t *testing.T) {
	const draft = `{"text":"Darker.","design":{"layout":"cards"}}`
	quoted, _ := json.Marshal(draft)
	chatReply := `{"choices":[{"message":{"content":` + string(quoted) + `}}]}`
	replies := map[string]string{
		"openai":      chatReply,
		ProviderLocal: chatReply,
		"anthropic":   `{"content":[{"type":"text","text":` + string(quoted) + `}]}`,
		"gemini":      `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":` + string(quoted) + `}]}}]}`,
	}
	request := Request{Mode: "board", Prompt: "darker"}
	check := func(t *testing.T, sent string, result Result, err error) {
		t.Helper()
		if !strings.Contains(sent, "guest tap board") || strings.Contains(sent, "brewing assistant") || !strings.Contains(sent, "board-marker") {
			t.Error("wrong instructions or missing context")
		}
		if err != nil || result.Text != "Darker." || string(result.Design) != `{"layout":"cards"}` || result.Recipe != nil || len(result.Limitations) != 0 {
			t.Fatalf("result %+v: %v", result, err)
		}
	}
	for provider, reply := range replies {
		t.Run(provider, func(t *testing.T) {
			sent := make(chan string, 1)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				sent <- string(body)
				if provider == ProviderLocal {
					var in struct {
						Messages       []struct{ Role, Content string }
						ResponseFormat json.RawMessage `json:"response_format"`
					}
					if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
						t.Errorf("unexpected local endpoint: %s %s", r.Method, r.URL.Path)
					}
					if err := json.Unmarshal(body, &in); err != nil {
						t.Errorf("invalid local chat request: %v", err)
					}
					if len(in.Messages) == 0 || in.Messages[0].Role != "system" || in.Messages[0].Content != boardPrompt {
						t.Error("local board request omitted the board system message")
					}
					if in.ResponseFormat != nil {
						t.Errorf("unexpected board response format: %s", in.ResponseFormat)
					}
				}
				_, _ = io.WriteString(w, reply)
			}))
			defer api.Close()
			c := New()
			c.OpenAIURL, c.AnthropicURL, c.GeminiModelsURL = api.URL, api.URL, api.URL
			cfg := Config{Provider: provider, Enabled: true, Model: "test-model", BaseURL: api.URL}
			result, err := c.Assist(t.Context(), cfg, "secret", request, "board-marker")
			select {
			case body := <-sent:
				check(t, body, result, err)
				if provider == "gemini" && !strings.Contains(body, "application/json") {
					t.Error("Gemini was not asked for JSON")
				}
			default:
				t.Fatalf("provider missed the board request: %v", err)
			}
		})
	}
	t.Run("claude subscription", func(t *testing.T) {
		response, _ := json.Marshal(map[string]any{"type": "result", "result": draft})
		runner := &fakeClaudeRunner{auth: `{"loggedIn":true,"authMethod":"claude.ai"}`, response: string(response)}
		c := New()
		c.CLI = runner
		result, err := c.Assist(t.Context(), Config{Provider: "anthropic", AuthMode: AuthSubscription, Enabled: true, Model: "sonnet"}, "", request, "board-marker")
		last := runner.commands[len(runner.commands)-1]
		check(t, strings.Join(last.Args, " ")+last.Stdin, result, err)
	})
	t.Run("chatgpt subscription", func(t *testing.T) {
		delta, _ := json.Marshal(map[string]string{"type": "response.output_text.delta", "delta": draft})
		sent := ""
		c := NewChatGPT()
		c.HTTP = &http.Client{Transport: chatGPTRoundTrip(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			sent = string(body)
			return chatGPTHTTP(200, "data: "+string(delta)+"\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"), nil
		})}
		result, err := c.Assist(t.Context(), chatGPTConnected(), Config{Enabled: true, Provider: "openai", AuthMode: AuthSubscription, Model: "test-model"}, request, "board-marker")
		check(t, sent, result, err)
	})
}

func TestLocalBoardResponseWithoutDesign(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"I changed the look."}}]}`)
	}))
	defer api.Close()
	cfg := Config{Provider: ProviderLocal, Enabled: true, Model: "test-model", BaseURL: api.URL}
	_, err := New().Assist(t.Context(), cfg, "", Request{Mode: "board", Prompt: "Larger tap numbers"}, nil)
	if !errors.Is(err, ErrNoDesign) {
		t.Fatalf("expected a design error for the delivered answer, got %v", err)
	}
}
