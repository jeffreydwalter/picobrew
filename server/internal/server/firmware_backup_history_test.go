package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
)

func TestPreviousReleaseBackupChecksArchivedBuild(t *testing.T) {
	s, _, _ := newTestServer(t)
	img, data := ccTestRunningFirmware(t, "historical-unit", "pico-s", "", "1.0.0", "older build")
	old, err := firmware.ValidateArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	_, different := ccTestRunningFirmware(t, "historical-unit", "pico-s", "", "1.0.0", "active release")
	current, err := firmware.ValidateArchive(different)
	if err != nil {
		t.Fatal(err)
	}
	anchor := strings.Repeat("1", 40)
	history := []firmware.HistoricalRelease{{CatalogCommit: anchor, Release: firmware.Release{Kind: "standalone", Candidate: old, SourceCommit: anchor, ArchiveSHA256: firmware.Digest(data)}}}
	active := firmware.ReleaseCatalog{Settings: firmware.Settings{Repository: firmware.DefaultRepository}, Commit: strings.Repeat("2", 40), ReleaseChannel: "stable", Releases: []firmware.Release{{Candidate: current, Kind: "standalone", ArchiveSHA256: firmware.Digest(different), SourceCommit: strings.Repeat("3", 40)}}}
	calls := 0
	corrupt := false
	s.firmwareGitHub.HTTP = &http.Client{Transport: firmwareTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://raw.githubusercontent.com/jeffreydwalter/picobrew/"+anchor+"/firmware/pico-s-pro/modified/releases/pico-s/1.0.0.zip" {
			t.Fatalf("unexpected source %s", req.URL)
		}
		body := data
		if corrupt {
			body = different
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}
	bad := img
	bad.SHA256 = strings.Repeat("f", 64)
	if _, _, err := s.fetchFirmwareBackup(context.Background(), bad, active, history, nil); !errors.Is(err, errNoFirmwareBackup) || calls != 0 {
		t.Fatalf("nonmatching application fetched: %v, calls %d", err, calls)
	}
	p, got, err := s.fetchFirmwareBackup(context.Background(), img, active, history, nil)
	if err != nil || calls != 1 || !bytes.Equal(got, data) || p.ID != firmware.Digest(data) || p.Provenance.Commit != anchor || p.Provenance.Source != firmware.HistoricalBackupSource {
		t.Fatalf("archived source: %+v, calls %d, %v", p, calls, err)
	}
	if !active.Withdrawn(p) || !(firmware.ReleaseCatalog{}).Withdrawn(p) {
		t.Fatal("historical retrieval advertised a withdrawn build")
	}
	active.Releases = append(active.Releases, history[0].Release)
	if active.Withdrawn(p) {
		t.Fatal("active release cannot be selected after backup")
	}
	corrupt = true
	if _, _, err := s.fetchFirmwareBackup(context.Background(), img, firmware.ReleaseCatalog{}, history, nil); err == nil {
		t.Fatal("accepted a different same-version archive")
	}
}
