package device

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
)

const backupTestUID = "001122334455"

var backupTestPaths = []string{"/index.html", "/app.js", "/api-explorer.js", "/history.js", "/style.css"}

func webBackupFixture(t *testing.T) ([5][]byte, [5]string) {
	t.Helper()
	var assets [5][]byte
	var hashes [5]string
	for i, path := range backupTestPaths {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write([]byte("device asset for " + path)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		assets[i] = buf.Bytes()
		hashes[i] = firmware.Digest(assets[i])
	}
	return assets, hashes
}

func TestRunningFirmwareCCIncludesStoredWebAssets(t *testing.T) {
	for _, model := range []struct{ model, display string }{
		{"pico-pro", ""}, {"pico-s", ""}, {"pico-c", "ssd1325"}, {"pico-c", "ssd1309"},
	} {
		t.Run(model.model+model.display, func(t *testing.T) {
			assets, hashes := webBackupFixture(t)
			source := firmware.Digest([]byte("original"))
			size := 8
			p := testPico(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("backup touched device: %s %s", r.Method, r.URL.Path)
				}
				switch r.URL.Path {
				case "/api/v1":
					replyJSON(w, 200, domain.Capabilities{APIVersion: 1, Model: model.model, DisplayVariant: model.display, FirmwareVersion: "1.0.0", HubOTAV1: true})
				case "/api/v1/ota":
					replyJSON(w, 200, otaState{otaIdentity: otaIdentity{UID: backupTestUID, Model: model.model, DisplayVariant: model.display, Digest: source}, Size: size, OK: true})
				default:
					i := slices.Index(backupTestPaths, r.URL.Path)
					if i < 0 {
						t.Errorf("unexpected path %s", r.URL.Path)
						http.NotFound(w, r)
						return
					}
					if r.Header.Get("Accept-Encoding") != "gzip" {
						t.Error("firmware archive requires exact on-device gzip bytes")
					}
					w.Header().Set("Content-Type", []string{"text/html", "application/javascript", "application/javascript", "application/javascript", "text/css"}[i])
					w.Header().Set("Content-Encoding", "gzip")
					w.Header().Set("Content-Length", strconv.Itoa(len(assets[i])))
					_, _ = w.Write(assets[i])
				}
			})
			image, err := p.RunningFirmware(context.Background(), backupTestUID, model.model, model.display)
			if err != nil || image.UID != backupTestUID || image.Model != model.model || image.DisplayVariant != model.display ||
				image.Version != "1.0.0" || image.SHA256 != source || image.Size != size || image.WebSHA256 != hashes {
				t.Fatalf("CC3200 image %+v: %v", image, err)
			}

			// The application has the same public version, but a stored asset changed.
			// Reject the firmware update before entering recovery or writing any bytes.
			assets[1] = assets[0]
			target := firmware.UpdatePayload{Candidate: firmware.Candidate{Model: model.model, DisplayVariant: model.display, FirmwareVersion: "2.0.0", BinarySHA256: firmware.Digest([]byte("replacement"))}, BackupImage: &image}
			if err := p.InstallFirmware(context.Background(), backupTestUID, target, "", func(stage string) error {
				t.Errorf("installation advanced to %s after the source website changed", stage)
				return nil
			}); err == nil {
				t.Fatal("updated changed website")
			}
		})
	}
}

func backupESPInfo(model string, bank int) espBootInfo {
	info := espBootInfo{UID: backupTestUID, Model: model, Protocol: firmware.ESP32FactoryProtocol, Mode: "application", Version: "1.0.0",
		Capacity: firmware.FactoryApplicationLimit(model), RunningSHA: firmware.Digest([]byte("installed")), RunningSize: 9}
	if model == "picoferm" {
		next := 1 - bank
		trial := false
		info.Protocol = firmware.FermABProtocol
		info.Capacity = firmware.FermBankLimit
		info.BootstrapSHA = firmware.Digest([]byte("loader"))
		info.RunningBank, info.TargetBank, info.Trial = &bank, &next, &trial
	}
	return info
}

func backupESPClient(t *testing.T, info *espBootInfo, display string) *pico {
	t.Helper()
	return testPico(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected device mutation: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/api/v1":
			replyJSON(w, 200, domain.Capabilities{APIVersion: 1, Model: info.Model, DisplayVariant: display, FirmwareVersion: info.Version, OTAProtocol: info.Protocol})
		case espUpdater:
			replyJSON(w, 200, info)
		default:
			t.Errorf("unexpected inspection: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
}

func TestRunningFirmwareESPAndSourceGuard(t *testing.T) {
	for _, m := range []struct {
		model, display string
		bank           int
	}{{"z-series", "ssd1325", 0}, {"picostill", "", 0}, {"picoferm", "", 0}, {"picoferm", "", 1}} {
		t.Run(m.model+strconv.Itoa(m.bank), func(t *testing.T) {
			info := backupESPInfo(m.model, m.bank)
			p := backupESPClient(t, &info, m.display)
			image, err := p.RunningFirmware(context.Background(), backupTestUID, m.model, m.display)
			if err != nil || image.Size != info.RunningSize || image.SHA256 != info.RunningSHA || image.Model != m.model || image.Version != info.Version || image.UID != backupTestUID ||
				image.Protocol != info.Protocol || image.BootstrapSHA256 != info.BootstrapSHA {
				t.Fatalf("ESP image %+v: %v", image, err)
			}
			if m.model == "picoferm" && (image.Bank == nil || *image.Bank != m.bank) {
				t.Fatalf("wrong running bank %v", image.Bank)
			}
			data := []byte("next application")
			target := firmware.UpdatePayload{Candidate: firmware.Candidate{Model: m.model, ModelFamily: m.model, OTAProtocol: info.Protocol, FirmwareVersion: "2.0.0", BinaryBytes: len(data), BinarySHA256: firmware.Digest(data)}, BackupImage: &image}
			target.Files[0] = data
			if m.model == "picoferm" {
				target.PicoFerm = &firmware.PicoFermUpdate{BootstrapSHA256: info.BootstrapSHA}
				for i := range target.PicoFerm.Banks {
					target.PicoFerm.Banks[i] = firmware.PicoFermBank{Bank: i, Size: len(data), Image: data, SHA256: firmware.Digest(data)}
				}
			}
			info.RunningSHA = firmware.Digest([]byte("manually flashed other build"))
			if err := p.InstallFirmware(context.Background(), backupTestUID, target, "", func(stage string) error {
				t.Errorf("stale backup allowed install to reach %s", stage)
				return nil
			}); err == nil {
				t.Fatal("installation accepted a source image different from the backup")
			}
		})
	}
}

func TestRunningFirmwareESPRequiresConfirmedSource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*espBootInfo)
	}{
		{"wrong unit", func(i *espBootInfo) { i.UID = "different" }},
		{"recovery", func(i *espBootInfo) { i.Mode = "recovery" }},
		{"trial", func(i *espBootInfo) { *i.Trial = true }},
		{"unknown running bank", func(i *espBootInfo) { i.RunningBank = nil }},
		{"wrong target bank", func(i *espBootInfo) { *i.TargetBank = *i.RunningBank }},
		{"missing image digest", func(i *espBootInfo) { i.RunningSHA = "" }},
		{"invalid bootstrap", func(i *espBootInfo) { i.BootstrapSHA = strings.Repeat("x", 64) }},
		{"oversize", func(i *espBootInfo) { i.RunningSize = i.Capacity + 1 }},
		{"empty image", func(i *espBootInfo) { i.RunningSize = 0 }},
		{"unknown version", func(i *espBootInfo) { i.Version = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := backupESPInfo("picoferm", 1)
			tc.change(&info)
			p := backupESPClient(t, &info, "")
			if image, err := p.RunningFirmware(context.Background(), backupTestUID, "picoferm", ""); err == nil {
				t.Fatalf("accepted an unconfirmed image %+v", image)
			}
		})
	}
}

func TestRunningFirmwareCCRejectsUnverifiedReadback(t *testing.T) {
	good := otaState{otaIdentity: otaIdentity{UID: backupTestUID, Model: "pico-s", Digest: firmware.Digest([]byte("original"))}, Size: 8, OK: true}
	assets, _ := webBackupFixture(t)
	for _, tc := range []struct {
		name       string
		edit       func(*otaState)
		status     int
		encoding   string
		extraBytes int
	}{
		{name: "different brewer", edit: func(s *otaState) { s.UID = "other" }},
		{name: "trial boot", edit: func(s *otaState) { s.Trial = true }},
		{name: "absent asset", status: http.StatusNotFound, encoding: "gzip"},
		{name: "asset unavailable", status: http.StatusServiceUnavailable, encoding: "gzip"},
		{name: "missing compressed header", status: http.StatusOK},
		{name: "wrong compressed header", status: http.StatusOK, encoding: "br"},
		{name: "truncated asset", status: http.StatusOK, encoding: "gzip", extraBytes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := good
			if tc.edit != nil {
				tc.edit(&state)
			}
			p := testPico(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("unexpected mutation %s %s", r.Method, r.URL.Path)
				}
				switch r.URL.Path {
				case "/api/v1/ota":
					replyJSON(w, http.StatusOK, state)
				case "/api/v1":
					replyJSON(w, http.StatusOK, domain.Capabilities{Model: good.Model, FirmwareVersion: "1.0.0", HubOTAV1: true})
				default:
					idx := slices.Index(backupTestPaths, r.URL.Path)
					if tc.edit != nil || idx < 0 {
						t.Errorf("unexpected read %s", r.URL.Path)
						http.NotFound(w, r)
						return
					}
					encoding, status, length := "gzip", http.StatusOK, len(assets[idx])
					if r.URL.Path == "/history.js" {
						encoding, status, length = tc.encoding, tc.status, length+tc.extraBytes
					}
					if encoding != "" {
						w.Header().Set("Content-Encoding", encoding)
					}
					w.Header().Set("Content-Length", strconv.Itoa(length))
					w.WriteHeader(status)
					_, _ = w.Write(assets[idx])
				}
			})
			if img, err := p.RunningFirmware(context.Background(), backupTestUID, good.Model, ""); err == nil {
				t.Fatalf("unverified backup returned %+v", img)
			}
		})
	}
}
