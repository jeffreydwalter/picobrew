package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
)

// Use the archived release artifacts, including both bank-specific PicoFerm
// applications. The standalone Hub can run the suite without this repository.
func TestFirmwareBackupAcrossWirelessModels(t *testing.T) {
	root := os.Getenv("PICO_FIRMWARE_LIBRARY")
	if root == "" {
		root = "../../../firmware"
	}
	index, err := os.ReadFile(filepath.Join(root, "releases.json"))
	if errors.Is(err, os.ErrNotExist) && os.Getenv("PICO_FIRMWARE_LIBRARY") == "" {
		t.Skip("model release archives are outside the standalone Hub")
	}
	if err != nil {
		t.Fatal(err)
	}
	var catalog firmware.ReleaseCatalog
	if err := json.Unmarshal(index, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, r := range catalog.Releases {
		if !r.WirelessPackage() {
			continue
		}
		label := filepath.Join(r.Model, r.DisplayVariant)
		t.Run(label, func(t *testing.T) {
			archive, err := os.ReadFile(filepath.Join(root, r.ModelFamily, "modified", "releases", r.Model, r.DisplayVariant, r.FirmwareVersion+".zip"))
			if err != nil {
				t.Fatal(err)
			}
			if err := firmware.ValidateRelease(archive, r); err != nil {
				t.Fatal(err)
			}
			img := firmware.RunningImage{
				UID: "backup-test-unit", Model: r.Model, DisplayVariant: r.DisplayVariant, Version: r.FirmwareVersion,
				Protocol: r.OTAProtocol, SHA256: r.BinarySHA256, Size: r.BinaryBytes,
			}
			if r.SupportsCC3200OTA() {
				payload, err := firmware.ReadUpdatePayload(archive)
				if err != nil {
					t.Fatal(err)
				}
				for i, data := range payload.Files[1:] {
					img.WebSHA256[i] = firmware.Digest(data)
				}
			}
			if r.SupportsFermOTA() {
				payload, err := firmware.ReadPicoFermUpdate(archive, r.Candidate)
				if err != nil {
					t.Fatal(err)
				}
				for _, bank := range payload.PicoFerm.Banks {
					t.Run("bank"+strconv.Itoa(bank.Bank), func(t *testing.T) {
						bankImage := img
						bankImage.BootstrapSHA256 = payload.PicoFerm.BootstrapSHA256
						bankImage.Bank, bankImage.Size, bankImage.SHA256 = &bank.Bank, len(bank.Image), firmware.Digest(bank.Image)
						testExplicitFirmwareBackup(t, r, bankImage, archive)
					})
				}
				return
			}
			if r.Model == "z-series" {
				img.DisplayVariant = "ssd1325"
			}
			testExplicitFirmwareBackup(t, r, img, archive)
		})
	}
}

func testExplicitFirmwareBackup(t *testing.T, r firmware.Release, img firmware.RunningImage, archive []byte) {
	t.Helper()
	dir := newTestDataDir(t)
	s, h, c, stop := startFirmwareServer(t, dir)
	c.Timeout = 90 * time.Second
	csrf := signIn(t, c, h.URL)
	remoteSource := r.Model == "z-series"
	var serveVerifiedFile atomic.Bool
	if remoteSource {
		commit := strings.Repeat("a", 40)
		catalog := firmware.ReleaseCatalog{Settings: firmware.Settings{Repository: firmware.DefaultRepository}, Commit: commit, Checked: time.Now().UTC(), Releases: []firmware.Release{r}}
		if _, err := s.db.Put("config", firmwareCatalogKey, catalog, 0); err != nil {
			t.Fatal(err)
		}
		s.firmwareGitHub.HTTP = &http.Client{Transport: firmwareTransport(func(req *http.Request) (*http.Response, error) {
			expected := "/" + firmware.DefaultRepository + "/" + commit + "/firmware/z-series/modified/releases/z-series/" + r.FirmwareVersion + ".zip"
			if req.URL.Host != "raw.githubusercontent.com" || req.URL.Path != expected {
				return nil, errors.New("unexpected release path")
			}
			source := archive
			if !serveVerifiedFile.Load() {
				source = []byte("invalid archive from source")
			}
			return fixtureGitHubResponse(req, map[string][]byte{r.FirmwareVersion + ".zip": source}), nil
		})}
	} else {
		if _, _, err := s.saveFirmwarePackage(archive, r.Candidate, firmware.Provenance{Source: "library"}); err != nil {
			t.Fatal(err)
		}
		s.firmwareGitHub.HTTP = &http.Client{Transport: firmwareTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })}
	}
	caps := domain.Capabilities{Model: r.Model, ModelFamily: r.ModelFamily, DisplayVariant: img.DisplayVariant, FirmwareVersion: r.FirmwareVersion, OTAProtocol: r.OTAProtocol, HubOTAV1: r.SupportsCC3200OTA()}
	status := domain.Status{Model: r.Model, ModelFamily: r.ModelFamily, DisplayVariant: img.DisplayVariant, DeviceUID: img.UID, Ready: true}
	a := &resumeFirmwareAdapter{pairingAdapter: &pairingAdapter{status: status, caps: caps}, stages: make(chan string, 1), running: img}
	registered := domain.Device{ID: "brewer", Model: r.Model, ModelSource: "firmware", Enabled: true, Adapter: "pico-standalone"}
	d := s.attach(registered, nil)
	d.adapter = a
	if _, err := s.verifiedStatus(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	path := h.URL + "/api/v1/devices/brewer/firmware"
	if code, b := request(t, c, "GET", path, "", nil, nil); code != 200 {
		t.Fatalf("browse firmware: %d %s", code, b)
	}
	if _, err := os.Stat(filepath.Join(dir, "firmware-backups")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("browsing created the backup directory: %v", err)
	}
	if code, _ := request(t, c, "POST", path+"/backup", "", map[string]string{"device_uid": img.UID}, nil); code != 403 {
		t.Fatalf("backup without CSRF token: %d", code)
	}
	if code, _ := request(t, c, "POST", path+"/backup", csrf, map[string]string{"device_uid": "different-machine"}, nil); code != 409 {
		t.Fatalf("backed up a different device: %d", code)
	}
	backup := func() (int, []byte) {
		return request(t, c, "POST", path+"/backup", csrf, map[string]string{"device_uid": img.UID}, nil)
	}
	a.running.SHA256 = firmware.Digest([]byte("different build with the same version"))
	if code, b := backup(); code == 200 {
		t.Fatalf("backed up the wrong image: %s", b)
	}
	a.running = img
	if r.SupportsCC3200OTA() {
		a.running.WebSHA256[1] = firmware.Digest([]byte("different website with the same application"))
		if code, b := backup(); code == 200 {
			t.Fatalf("backed up the wrong website: %s", b)
		}
		a.running = img
	}
	if remoteSource {
		if code, b := backup(); code == 200 {
			t.Fatalf("backed up a corrupt source response: %s", b)
		}
		serveVerifiedFile.Store(true)
	}
	code, body := backup()
	var result struct {
		PackageID string `json:"package_id"`
		SHA256    string `json:"binary_sha256"`
		UID       string `json:"device_uid"`
	}
	if code != 200 || json.Unmarshal(body, &result) != nil || result.PackageID != r.ArchiveSHA256 || result.SHA256 != img.SHA256 || result.UID != img.UID {
		t.Fatalf("backup: %d %s", code, body)
	}
	if len(a.stages) != 0 {
		t.Fatal("backup-only invoked installation")
	}
	if !remoteSource {
		code, body = request(t, c, "DELETE", h.URL+"/api/v1/firmware/packages/"+r.ArchiveSHA256, csrf, nil, nil)
		if code != 200 && code != 204 {
			t.Fatalf("removing the staged file: %d %s", code, body)
		}
	}
	stop()
	s, h, c, stop = startFirmwareServer(t, dir)
	c.Timeout = 90 * time.Second
	defer stop()
	signIn(t, c, h.URL)
	code, body = request(t, c, "GET", h.URL+"/api/v1/firmware/backups/"+r.ArchiveSHA256+"/download", "", nil, nil)
	if code != 200 || !bytes.Equal(body, archive) {
		t.Fatalf("download of saved bytes after restart and staged file removal: %d, %d bytes", code, len(body))
	}
	s.attach(registered, nil) // The brewer has not connected since the restart.
	code, body = request(t, c, "GET", h.URL+"/api/v1/devices/brewer/firmware", "", nil, nil)
	var view firmware.MachineFirmware
	if code != 200 || json.Unmarshal(body, &view) != nil || view.InstallSupported || view.LastBackup == nil || view.LastBackup.PackageID != r.ArchiveSHA256 {
		t.Fatalf("offline pinned brewer lost its backup: %d %s", code, body)
	}
}

func TestInstallRetainedBuildByIDWithoutStagedCopy(t *testing.T) {
	s, h, c, stop := startFirmwareServer(t, newTestDataDir(t))
	defer stop()
	csrf := signIn(t, c, h.URL)
	s.firmwareGitHub.HTTP = &http.Client{Transport: firmwareTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })}
	const uid = "brewer-uid"
	makeBuild := func(version, build string) (firmware.RunningImage, string) {
		t.Helper()
		running, archive := ccTestRunningFirmware(t, uid, "pico-s", "", version, build)
		code, body := uploadFirmware(t, c, h.URL, csrf, archive, nil)
		if code != 201 {
			t.Fatalf("stage %s %s: %d %s", version, build, code, body)
		}
		return running, parseFirmwarePackage(t, body).ID
	}
	first, firstID := makeBuild("1.2.0", "first build")
	revised, revisedID := makeBuild("1.2.0", "second build")
	newer, newerID := makeBuild("2.0.0", "next release")
	a := &resumeFirmwareAdapter{pairingAdapter: &pairingAdapter{
		status: domain.Status{DeviceUID: uid, Model: "pico-s", ModelFamily: "pico-s-pro", Ready: true},
		caps:   domain.Capabilities{Model: "pico-s", ModelFamily: "pico-s-pro", FirmwareVersion: first.Version, HubOTAV1: true},
	}, running: first, stages: make(chan string, 1)}
	d := s.attach(domain.Device{ID: "brewer", Model: "pico-s", ModelSource: "firmware", Enabled: true, Adapter: "pico-standalone"}, nil)
	d.adapter = a
	if _, err := s.verifiedStatus(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	path := h.URL + "/api/v1/devices/brewer/firmware"
	for _, item := range []struct {
		img firmware.RunningImage
		id  string
	}{{first, firstID}, {revised, revisedID}} {
		a.running = item.img
		code, body := request(t, c, "POST", path+"/backup", csrf, map[string]string{"device_uid": uid}, nil)
		var backup firmware.BackupReceipt
		if code != 200 || json.Unmarshal(body, &backup) != nil || backup.PackageID != item.id || backup.SHA256 != item.img.SHA256 {
			t.Fatalf("backup selected a different build: %d %s", code, body)
		}
	}
	targets := map[string]firmware.RunningImage{firstID: first, revisedID: revised, newerID: newer}
	install := func(id, expectedBackup string) {
		t.Helper()
		a.observe = func(p firmware.UpdatePayload) {
			if firmware.Digest(p.Files[0]) != targets[id].SHA256 || p.BackupImage == nil || p.BackupImage.SHA256 != targets[expectedBackup].SHA256 {
				t.Errorf("unexpected target or outgoing image passed to the device: target %s, backup %+v", p.BinarySHA256, p.BackupImage)
			}
		}
		code, body := request(t, c, "POST", path+"/install", csrf, map[string]any{"package_id": id, "device_uid": uid, "confirm": true}, nil)
		var initial firmware.InstallReceipt
		if code != 202 || json.Unmarshal(body, &initial) != nil || initial.Backup == nil || initial.Backup.PackageID != expectedBackup || initial.PackageID != id {
			t.Fatalf("install with prior backup: %d %s", code, body)
		}
		select {
		case <-a.stages:
		case <-time.After(5 * time.Second):
			t.Fatal("adapter never received installation")
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			var receipt firmware.InstallReceipt
			if _, err := s.db.Get("firmware-install", "brewer", &receipt); err != nil {
				t.Fatal(err)
			}
			if receipt.State == "installed" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("install never completed: %+v", receipt)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	install(newerID, revisedID)
	a.running = newer
	a.mu.Lock()
	a.caps.FirmwareVersion = newer.Version
	a.mu.Unlock()
	if _, err := s.verifiedStatus(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{firstID, revisedID} {
		if code, body := request(t, c, "DELETE", h.URL+"/api/v1/firmware/packages/"+id, csrf, nil, nil); code != 200 {
			t.Fatalf("delete staged file: %d %s", code, body)
		}
	}
	code, body := request(t, c, "GET", path, "", nil, nil)
	var view struct {
		Packages []struct {
			ID       string `json:"id"`
			Version  string `json:"firmware_version"`
			BackedUp bool   `json:"backed_up"`
		} `json:"packages"`
	}
	if code != 200 || json.Unmarshal(body, &view) != nil {
		t.Fatalf("machine packages: %d %s", code, body)
	}
	retained := map[string]int{}
	for _, p := range view.Packages {
		if p.BackedUp && p.Version == first.Version {
			retained[p.ID]++
		}
	}
	if len(retained) != 2 || retained[firstID] != 1 || retained[revisedID] != 1 {
		t.Fatalf("retained source builds: %v", retained)
	}
	if code, body := request(t, c, "POST", path+"/install", csrf, map[string]any{"package_id": firstID, "device_uid": "different-machine", "confirm": true}, nil); code != 409 || len(a.stages) != 0 {
		t.Fatalf("restore accepted a different unit: %d %s", code, body)
	}
	install(firstID, newerID)
}
