package server

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStockZSyncOwnerRoutes(t *testing.T) {
	_, h, c := newTestServer(t)
	base := h.URL + "/api/v1"
	const sync = "/stock-z-sync"
	const archive = "/stock-z-firmware-images"
	const module = "/240ac41d9ae4"
	operations := []struct{ method, path string }{
		{"GET", sync}, {"POST", sync}, {"DELETE", sync + module},
		{"POST", sync + module + "/recipes"}, {"DELETE", sync + module + "/recipes/ale"},
		{"GET", sync + module + "/firmware"}, {"PUT", sync + module + "/firmware"}, {"DELETE", sync + module + "/firmware"},
		{"GET", archive}, {"PUT", archive + "/0.0.116"}, {"GET", archive + "/0.0.119/download"},
	}
	for _, op := range operations {
		code, _ := request(t, c, op.method, base+op.path, "", nil, nil)
		if code != 401 {
			t.Errorf("%s %s without owner session: %d", op.method, op.path, code)
		}
	}
	csrf := signIn(t, c, h.URL)
	for _, op := range operations {
		if op.method == "GET" {
			continue
		}
		code, _ := request(t, c, op.method, base+op.path, "", nil, nil)
		if code != 403 {
			t.Errorf("%s %s without CSRF: %d", op.method, op.path, code)
		}
		code, _ = request(t, c, op.method, base+op.path, csrf, nil, map[string]string{"Origin": "https://different.example"})
		if code != 403 {
			t.Errorf("%s %s with different origin: %d", op.method, op.path, code)
		}
	}
}

func TestStockZSyncBrowserTrafficDoesNotRegister(t *testing.T) {
	_, h, c := newTestServer(t)
	const uid = "240ac41d9ae4"
	path := h.URL + "/Vendors/input.cshtml?type=ZState&token=" + uid
	body := map[string]any{"CurrentFirmware": "0.0.116", "BoilerType": 0}
	for _, headers := range []map[string]string{{"Origin": h.URL}, {"Sec-Fetch-Site": "cross-site"}} {
		if code, _ := request(t, c, "PUT", path, "", body, headers); code != 403 {
			t.Fatalf("browser check-in returned %d", code)
		}
	}
	signIn(t, c, h.URL)
	if code, fleet := request(t, c, "GET", h.URL+"/api/v1/stock-z-sync", "", nil, nil); code != 200 || strings.Contains(string(fleet), uid) {
		t.Fatalf("browser check-in changed the fleet: %d %s", code, fleet)
	}
}

func TestStockZSyncDisabledInSimulation(t *testing.T) {
	s, err := New(Config{DataDir: newTestDataDir(t), Demo: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := httptest.NewServer(s)
	defer h.Close()
	const checkIn = "/Vendors/input.cshtml?type=ZState&token=240ac41d9ae4"
	if code, body := request(t, h.Client(), "PUT", h.URL+checkIn, "", map[string]any{"CurrentFirmware": "0.0.116", "BoilerType": 0}, nil); code != 404 {
		t.Fatalf("simulation accepted live Z check-in: %d %s", code, body)
	}
}
