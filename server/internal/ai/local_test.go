package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestLocalURL(t *testing.T) {
	for address, want := range map[string]string{
		"http://192.168.1.20:11434/v1":   "http://192.168.1.20:11434/v1",
		" http://192.168.1.20:11434/ ":   "http://192.168.1.20:11434/v1",
		"https://models.example/api/v1/": "https://models.example/api/v1",
	} {
		if got, err := LocalURL(address); err != nil || got != want {
			t.Errorf("LocalURL(%q) = %q, %v; want %q", address, got, err, want)
		}
	}
	for _, address := range []string{"", "192.168.1.20:11434", "ftp://server/v1", "http://", "http://user:secret@server/v1", "http://server/v1?key=secret", "http://server/v1#models", "http://" + strings.Repeat("a", 520)} {
		if got, err := LocalURL(address); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("LocalURL(%q) = %q, %v", address, got, err)
		}
	}
}

func TestLocalRequestsUseAnOptionalKey(t *testing.T) {
	for _, key := range []string{"", "local-key"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			want := ""
			if key != "" {
				want = "Bearer " + key
			}
			if r.Header.Get("Authorization") != want || (key == "" && len(r.Header.Values("Authorization")) != 0) {
				t.Errorf("authorization = %q; want %q", r.Header.Get("Authorization"), want)
			}
			switch r.Method + " " + r.URL.Path {
			case "GET /v1/models":
				_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"zeta:8b"},{"id":"alpha:4b"},{"id":"alpha:4b"}]}`)
			case "POST /v1/chat/completions":
				var body struct {
					Model     string `json:"model"`
					MaxTokens int    `json:"max_tokens"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "alpha:4b" || body.MaxTokens != localMaxTokens {
					t.Errorf("unexpected request: %+v", body)
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Keep the mash steady."},"finish_reason":"stop"}]}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
		}))
		c := New()
		models, err := c.ListLocalModels(context.Background(), server.URL, key)
		if err != nil || len(models) != 2 || models[0].ID != "alpha:4b" || models[1].ID != "zeta:8b" {
			t.Fatalf("models = %+v, %v", models, err)
		}
		cfg := Config{Provider: ProviderLocal, Model: "alpha:4b", Enabled: true, BaseURL: server.URL + "/v1"}
		result, err := c.Assist(context.Background(), cfg, key, Request{Mode: "live", Prompt: "How is it going?"}, map[string]any{})
		if err != nil || result.Text != "Keep the mash steady." {
			t.Fatalf("result = %+v, %v", result, err)
		}
		if strings.Contains(strings.Join(result.Limitations, " "), "billing") {
			t.Errorf("billing notice shown for a local server: %v", result.Limitations)
		}
		server.Close()
	}
}

func TestLocalModelListResponses(t *testing.T) {
	for _, tc := range []struct {
		body, want string
		status     int
	}{
		{`{"object":"list","data":null}`, "", 200},
		{`{"object":"list","data":[]}`, "", 200},
		{`<html>local-key</html>`, "invalid model list", 200},
		{`{"message":"hello"}`, "invalid model list", 200},
		{`{"object":"list"}`, "invalid model list", 200},
		{`{"object":"list","data":[{"id":"bad\u0007id"}]}`, "invalid model identifier", 200},
		{`{"error":"local-key is wrong"}`, "HTTP 401", 401},
		{strings.Repeat(" ", 1<<20+1), "size limit", 200},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		models, err := New().ListLocalModels(context.Background(), server.URL, "local-key")
		if tc.want == "" && (err != nil || models == nil || len(models) != 0) {
			t.Errorf("empty list = %v, %v", models, err)
		}
		if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "local-key")) {
			t.Errorf("error = %v; want %q", err, tc.want)
		}
		server.Close()
	}
}

func TestLocalServerRefusesRedirectsAndLinkLocalAddresses(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed a redirect") }))
	defer target.Close()
	server := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	defer server.Close()
	if _, err := New().ListLocalModels(context.Background(), server.URL, "local-key"); err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Errorf("redirect error = %v", err)
	}
	for _, address := range []string{"169.254.169.254:80", "[fe80::1]:80", "0.0.0.0:80", "224.0.0.1:80"} {
		if localDial("tcp", address, nil) == nil {
			t.Errorf("accepted %s", address)
		}
	}
	for _, address := range []string{"127.0.0.1:11434", "[::1]:11434", "192.168.1.20:11434"} {
		if err := localDial("tcp", address, nil); err != nil {
			t.Errorf("refused %s: %v", address, err)
		}
	}
}

func TestLocalFailuresAreDistinct(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if _, err := New().ListLocalModels(context.Background(), closed.URL, ""); err == nil || !strings.Contains(err.Error(), "could not be reached") {
		t.Errorf("unreachable error = %v", err)
	}
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	slowCfg := Config{Provider: ProviderLocal, Model: "small", Enabled: true, BaseURL: slow.URL}
	if _, err := New().Assist(ctx, slowCfg, "", Request{Mode: "live"}, nil); err != errLocalTimeout {
		t.Errorf("timeout error = %v", err)
	}
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Part of an"},"finish_reason":"length"}]}`)
	}))
	defer short.Close()
	cfg := Config{Provider: ProviderLocal, Model: "small", Enabled: true, BaseURL: short.URL}
	if _, err := New().Assist(context.Background(), cfg, "", Request{Mode: "live", Prompt: "Help"}, nil); err == nil || !strings.Contains(err.Error(), "ran out of room") {
		t.Errorf("cut-off error = %v", err)
	}
}

func TestLocalAnswerRemovesReasoningAndRecipeWrapping(t *testing.T) {
	for _, tc := range []struct{ mode, text, want string }{
		{"live", "<think>Check {this}</think>\nAll good.", "All good."},
		{"live", "Okay, the user wants {this}.\n</think>\n\nAll good.", "All good."},
		{"live", "Hm. <THINKING>One</THINKING> <think>Two</think>\nAll good.", "All good."},
		{"live", "<think>Never finished", ""},
		{"recipe", "Use {this}.</think>{\"text\":\"A\",\"recipe\":{}} Enjoy {cheers}!", `{"text":"A","recipe":{}}`},
		{"live", "Use {mash} now.", "Use {mash} now."},
		{"recipe", "Here it is:\n```json\n{\"text\":\"A\",\"recipe\":{}}\n```\nEnjoy.", `{"text":"A","recipe":{}}`},
		{"recipe", "I can't do that.", "I can't do that."},
	} {
		if got := localAnswer(tc.text, tc.mode); got != tc.want {
			t.Errorf("localAnswer(%q) = %q; want %q", tc.text, got, tc.want)
		}
	}
}

func TestLocalRecipeRequestsNameTheAcceptedFormat(t *testing.T) {
	for _, mode := range []string{"recipe", "live"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Format struct {
					Type   string `json:"type"`
					Schema struct {
						Schema map[string]any `json:"schema"`
					} `json:"json_schema"`
				} `json:"response_format"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if want := mode == "recipe"; (in.Format.Type == "json_schema" && in.Format.Schema.Schema["type"] == "object") != want {
				t.Errorf("%s format = %+v", mode, in.Format)
			}
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"text\":\"A\",\"recipe\":{}}"}}]}`)
		}))
		cfg := Config{Provider: ProviderLocal, Model: "small", Enabled: true, BaseURL: server.URL}
		if _, err := New().Assist(context.Background(), cfg, "", Request{Mode: mode, Prompt: "Help"}, nil); err != nil {
			t.Error(err)
		}
		server.Close()
	}
}

func TestLocalRecipeExplainsAServerWithoutSchemaSupport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	defer server.Close()
	cfg := Config{Provider: ProviderLocal, Model: "small", Enabled: true, BaseURL: server.URL}
	for mode, want := range map[string]string{"recipe": "JSON schema", "live": "HTTP 400"} {
		if _, err := New().Assist(context.Background(), cfg, "", Request{Mode: mode, Prompt: "Help"}, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s error = %v; want %q", mode, err, want)
		}
	}
}

// Some servers refuse a strict schema that leaves a field optional.
func TestLocalRecipeFormatRequiresEveryField(t *testing.T) {
	var format any
	if err := json.Unmarshal(localRecipeFormat, &format); err != nil {
		t.Fatal(err)
	}
	var check func(any)
	check = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, item := range value {
				check(item)
			}
		case map[string]any:
			if fields, ok := value["properties"].(map[string]any); ok {
				required, _ := value["required"].([]any)
				if len(required) != len(fields) {
					t.Errorf("required = %v; fields = %v", required, fields)
				}
			}
			for _, item := range value {
				check(item)
			}
		}
	}
	check(format)
}

// The test clock exercises net/http deadlines without waiting in real time.
func TestAPIKeyAnswerDeadlines(t *testing.T) {
	for _, tt := range []struct {
		name, provider                        string
		setSeconds, wantSeconds, replySeconds int
	}{
		{"local default accepts 99 second answer", ProviderLocal, 0, 120, 99},
		{"local configured accepts longer answer", ProviderLocal, 240, 240, 150},
		{"local configured stops a slow answer", ProviderLocal, 2, 2, 3},
		{"cloud ignores local timeout", "openai", 240, 90, 99},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, err := New().answerClient(Config{Provider: tt.provider, LocalTimeoutSeconds: tt.setSeconds})
				if err != nil {
					t.Fatal(err)
				}
				client.Transport = modelRoundTrip(func(r *http.Request) (*http.Response, error) {
					deadline, bounded := r.Context().Deadline()
					if !bounded || time.Until(deadline) != time.Duration(tt.wantSeconds)*time.Second {
						t.Fatalf("deadline = %v, bounded = %v; expected %d seconds", time.Until(deadline), bounded, tt.wantSeconds)
					}
					select {
					case <-time.After(time.Duration(tt.replySeconds) * time.Second):
						return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
				})
				reply, err := client.Get("http://example.invalid/v1/chat/completions")
				if tt.replySeconds > tt.wantSeconds {
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("expected deadline, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				} else {
					reply.Body.Close()
				}
			})
		})
	}
}
