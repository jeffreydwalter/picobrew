package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
)

func TestBoardDesignIsCheckedSavedAndShownToGuests(t *testing.T) {
	f := newTapFixture(t)
	design := standardBoardDesign()
	f.call("PUT", "/taps/design", BoardDesignInput{Design: &design}, 409, nil)
	list := f.setup(2, true)
	design.Font, design.Hidden = "serif", []string{"ibu", "abv", "ibu"}
	f.call("PUT", "/taps/design", BoardDesignInput{&design, list.Revision}, 200, &list)
	if list.Design == nil || list.Design.Font != "serif" || !slices.Equal(list.Design.Hidden, []string{"abv", "ibu"}) {
		t.Fatalf("saved design: %+v", list.Design)
	}
	f.call("PUT", "/taps/design", BoardDesignInput{nil, list.Revision - 1}, 409, nil)

	// Tap settings cannot change the design.
	f.call("PUT", "/taps", map[string]any{"name": "Cellar", "taps": 2, "guest_board": true, "revision": list.Revision}, 200, &list)
	var board tapBoard
	status, body := request(t, &http.Client{}, "GET", f.url+"/tap-board", "", nil, nil)
	if err := json.Unmarshal(body, &board); status != 200 || err != nil || board.Name != "Cellar" || board.Design == nil || board.Design.Font != "serif" {
		t.Fatalf("guest board %d: %s", status, body)
	}

	for name, change := range map[string]func(*boardDesign){
		"layout":   func(d *boardDesign) { d.Layout = "carousel" },
		"font":     func(d *boardDesign) { d.Font = "x;} body{display:none" },
		"hidden":   func(d *boardDesign) { d.Hidden = []string{"name"} },
		"color":    func(d *boardDesign) { d.Colors.Line = "url(http://example.com)" },
		"contrast": func(d *boardDesign) { d.Colors.Text = d.Colors.Background },
	} {
		bad := standardBoardDesign()
		change(&bad)
		if body := f.call("PUT", "/taps/design", BoardDesignInput{&bad, list.Revision}, 422, nil); !strings.Contains(body, "invalid_design") {
			t.Errorf("%s: %s", name, body)
		}
	}
	var standard tapList
	f.call("PUT", "/taps/design", BoardDesignInput{nil, list.Revision}, 200, &standard)
	if standard.Design != nil {
		t.Fatalf("standard look kept a design: %+v", standard.Design)
	}
}

func TestBoardDesignNeedsTheOwner(t *testing.T) {
	f := newTapFixture(t)
	f.setup(1, true)
	for _, test := range []struct{ method, path string }{{"PUT", "/taps/design"}, {"POST", "/ai/assist"}} {
		if status, body := request(t, &http.Client{}, test.method, f.url+test.path, "", map[string]any{"mode": "board"}, nil); status != 401 {
			t.Errorf("%s without sign-in: %d %s", test.path, status, body)
		}
	}
}

func TestReadableColors(t *testing.T) {
	if got := contrast("#000000", "#ffffff"); got != 21 {
		t.Fatalf("black on white: %v", got)
	}
	if got := contrast("#777777", "#ffffff"); got < 4.47 || got > 4.48 {
		t.Fatalf("#777777 on white: %v", got)
	}
	for _, colors := range []boardColors{
		{Background: "#222222", Surface: "#222222", Text: "#333333", Muted: "#222222", Accent: "#111111"},
		{Background: "#ffffff", Surface: "#000000", Text: "#ffffff", Muted: "#000000", Accent: "#ff0000"},
		{Background: "#757575", Surface: "#757575", Text: "#757575", Muted: "#757575", Accent: "#757575"},
		{Background: "#ff0000", Surface: "#00ff00", Text: "#0000ff", Muted: "#00ffff", Accent: "#ffff00"},
		{Background: "#777777", Surface: "#808080", Text: "#ffffff", Muted: "#eeeeee", Accent: "#cccccc"},
	} {
		for _, pattern := range []string{"none", "dots"} {
			d := standardBoardDesign()
			d.Colors, d.Pattern = colors, pattern
			if !d.makeReadable() || !d.readable() {
				t.Errorf("%+v on %s became %+v", colors, pattern, d)
			}
		}
	}
	fine := standardBoardDesign()
	if !fine.readable() || fine.makeReadable() {
		t.Error("the standard look needed changes")
	}
	// Text can be clear on the background and lost on the pattern.
	fine.Colors = boardColors{Background: "#000000", Surface: "#000000", Text: "#ffffff", Muted: "#808080", Accent: "#ffffff", Line: "#ffffff"}
	if !fine.readable() {
		t.Error("gray on black was refused")
	}
	fine.Pattern = "stripes"
	if fine.readable() || !fine.makeReadable() || !fine.readable() || fine.Pattern != "stripes" {
		t.Errorf("text over a pattern: %+v", fine)
	}
}

func TestAssistantChangesTheBoardDesign(t *testing.T) {
	f := newTapFixture(t)
	list := f.setup(2, false)
	k := f.keg("Porter", "ready")
	f.keg("Secret batch", "conditioning")
	f.call("PUT", "/taps/1", TapChangeInput{KegID: k.ID, KegRevision: 1}, 200, nil)
	input := map[string]any{"mode": "board", "prompt": "Darker, please"}
	f.call("POST", "/ai/assist", input, 409, nil)

	reply, sent := "", ""
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 {
			t.Errorf("provider request: %+v %v", wire, err)
			return
		}
		if !strings.Contains(wire.Messages[0].Content, "guest tap board") {
			t.Error("board mode used the brewing instructions")
		}
		sent = wire.Messages[1].Content
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer provider.Close()
	f.s.aiClient = ai.New()
	f.s.aiClient.OpenAIURL = provider.URL
	f.call("PUT", "/ai/settings", map[string]any{"provider": "openai", "model": "m", "api_key": "test-ai-key", "enabled": true}, 200, nil)

	// The assistant changes the unsaved draft and keeps what it leaves out.
	draft := standardBoardDesign()
	draft.Font, draft.Hidden = "serif", []string{"ibu"}
	input["design"] = draft
	reply = "```json\n" + `{"text":"Darker.","design":{"layout":"cards","name":"Night","colors":{"background":"#101010","surface":"#181818","text":"#202020"}}}` + "\n```"
	var result ai.Result
	f.call("POST", "/ai/assist", input, 200, &result)
	var got boardDesign
	if err := json.Unmarshal(result.Design, &got); err != nil {
		t.Fatal(err)
	}
	if got.Layout != "cards" || got.Font != "serif" || !slices.Equal(got.Hidden, []string{"ibu"}) || got.Colors.Line != draft.Colors.Line || !got.readable() {
		t.Fatalf("changed design: %+v", got)
	}
	if result.Text != "Darker." || len(result.Limitations) != 1 || !strings.Contains(result.Limitations[0], "adjusted some colors") {
		t.Fatalf("result: %+v", result)
	}
	for _, private := range []string{"private", "Secret batch", "Porter", "Garage", k.ID, "9.5", "tapped", "test-ai-key"} {
		if strings.Contains(sent, private) {
			t.Errorf("the provider received %q", private)
		}
	}
	if !strings.Contains(sent, `"taps":2`) || !strings.Contains(sent, `"font":"serif"`) {
		t.Errorf("missing board context: %s", sent)
	}

	// Nothing is published or kept as brewing advice.
	var view tapListView
	f.call("GET", "/taps", nil, 200, &view)
	if view.Design != nil || view.Revision != list.Revision {
		t.Fatalf("the assistant saved a design: %+v", view.tapList)
	}
	if body := f.call("GET", "/ai/advice", nil, 200, nil); strings.TrimSpace(body) != "[]" {
		t.Fatalf("advice: %s", body)
	}

	// An answer that changes nothing leaves even the standard look alone.
	delete(input, "design")
	same, _ := json.Marshal(standardBoardDesign())
	for _, design := range []string{"{}", string(same)} {
		reply, result = `{"text":"I can't add a logo.","design":`+design+`}`, ai.Result{}
		f.call("POST", "/ai/assist", input, 200, &result)
		if result.Design != nil || result.Text != "I can't add a logo." {
			t.Errorf("unchanged design: %+v", result)
		}
	}

	// A long answer is cut short, and losing the pattern is not a surprise.
	reply, result = `{"text":"`+strings.Repeat("é", 5000)+`","design":{"pattern":"stripes","colors":{"background":"#808080","surface":"#808080","line":"#000000"}}}`, ai.Result{}
	f.call("POST", "/ai/assist", input, 200, &result)
	if got := len([]rune(result.Text)); got != boardReplyLength+1 {
		t.Errorf("reply length: %d", got)
	}
	if len(result.Limitations) != 1 || !strings.Contains(result.Limitations[0], "removed the pattern") {
		t.Errorf("limitations: %q", result.Limitations)
	}

	for _, bad := range []string{
		"Here is a nice dark board.",
		`{"text":"Done"}`,
		`{"text":"Done","design":null}`,
		`{"text":"Done","design":"dark"}`,
		`{"text":"Done","design":{"layout":"carousel"}}`,
		`{"text":"Done","design":{"colors":{"text":"white"}}}`,
		`{"text":"Done","design":{"hidden":"ibu"}}`,
	} {
		reply = bad
		if body := f.call("POST", "/ai/assist", input, 502, nil); !strings.Contains(body, ai.ErrNoDesign.Error()) || !strings.Contains(body, `"ai_design"`) {
			t.Errorf("%s: %s", bad, body)
		}
	}
	draft.Layout = "carousel"
	input["design"] = draft
	f.call("POST", "/ai/assist", input, 422, nil)
}
