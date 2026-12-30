package device

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
)

// FirmwareBackupReader identifies the exact application and replaceable assets
// currently in use. It makes authenticated, read-only requests to the device.
type FirmwareBackupReader interface {
	RunningFirmware(ctx context.Context, uid, model, display string) (firmware.RunningImage, error)
}

func (p *pico) RunningFirmware(ctx context.Context, uid, model, display string) (firmware.RunningImage, error) {
	if err := p.lock(ctx); err != nil {
		return firmware.RunningImage{}, err
	}
	defer p.unlock()
	remote := p.firmwareTransport()
	if uid == "" || p.key == "" {
		return firmware.RunningImage{}, otaFailure("A firmware backup requires a paired device with a verified identity")
	}
	if firmware.ValidVariant(model, display) {
		var state struct {
			otaIdentity
			OK    bool  `json:"ok"`
			Trial *bool `json:"trial"`
			Size  int   `json:"size"`
		}
		if err := remote.request(ctx, "GET", "/api/v1/ota", nil, &state, 200); err != nil {
			return firmware.RunningImage{}, err
		}
		if !state.OK || state.UID != uid || state.Model != model || state.DisplayVariant != display ||
			state.Trial == nil || *state.Trial || !firmware.ValidID(state.Digest) || state.Size <= 0 || state.Size > firmware.MaxBinaryBytes {
			return firmware.RunningImage{}, otaFailure("The brewer could not identify its confirmed running application for backup")
		}
		var caps domain.Capabilities
		if err := remote.request(ctx, "GET", "/api/v1", nil, &caps, 200); err != nil {
			return firmware.RunningImage{}, err
		}
		if !caps.HubOTAV1 || caps.OTAProtocol != "" || caps.FirmwareVersion == "" || caps.Model != model || caps.DisplayVariant != display {
			return firmware.RunningImage{}, otaFailure("The brewer could not confirm its firmware version and hardware for backup")
		}
		image := ccRunningImage(state.otaIdentity, state.Size, caps.FirmwareVersion)
		hashes, err := remote.websiteHashes(ctx)
		image.WebSHA256 = hashes
		if err != nil {
			return firmware.RunningImage{}, err
		}
		return image, nil
	}

	protocol := firmware.ESP32FactoryProtocol
	switch model {
	case "picoferm":
		protocol = firmware.FermABProtocol
	case "z-series", "picostill":
	default:
		return firmware.RunningImage{}, otaFailure("Use USB backup for this model")
	}
	if display != "" && !(model == "z-series" && display == "ssd1325") {
		return firmware.RunningImage{}, otaFailure("The device display does not match the supported backup profile")
	}
	info, err := remote.readESPInfo(ctx, uid, model, protocol)
	if err != nil {
		return firmware.RunningImage{}, err
	}
	return info.backupImage(display)
}

func ccRunningImage(id otaIdentity, size int, version string) firmware.RunningImage {
	return firmware.RunningImage{UID: id.UID, Model: id.Model, DisplayVariant: id.DisplayVariant,
		Version: version, SHA256: id.Digest, Size: size}
}

// An identical CC3200 binary can be paired with different matching-length
// website files. Verify the actual compressed bytes the OTA would replace.
func (p *pico) websiteHashes(ctx context.Context) ([5]string, error) {
	var hashes [5]string
	for i, path := range [...]string{"/index.html", "/app.js", "/api-explorer.js", "/history.js", "/style.css"} {
		endpoint := *p.base
		endpoint.Path = path
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return hashes, err
		}
		req.Close = true
		req.Header.Set("Authorization", "Bearer "+p.key)
		// The firmware stores gzip bytes. An explicit encoding keeps Go from
		// transparently decompressing them and hashing different content.
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := p.client.Do(req)
		if err != nil {
			return hashes, otaFailure("Could not read the brewer’s installed website for backup. Retry with the brewer online or use USB backup")
		}
		sum := sha256.New()
		n, err := io.Copy(sum, io.LimitReader(resp.Body, firmware.MaxAssetBytes+1))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Encoding") != "gzip" ||
			n <= 0 || n > firmware.MaxAssetBytes || (resp.ContentLength >= 0 && resp.ContentLength != n) {
			return hashes, otaFailure("Could not verify the brewer’s installed website for backup. Retry with the brewer online or use USB backup")
		}
		hashes[i] = hex.EncodeToString(sum.Sum(nil))
	}
	return hashes, nil
}

func (p *pico) checkCCBackup(ctx context.Context, state otaState, version string, saved firmware.RunningImage) error {
	current := ccRunningImage(state.otaIdentity, state.Size, version)
	hashes, err := p.websiteHashes(ctx)
	if err != nil {
		return err
	}
	current.WebSHA256 = hashes
	return checkBackedUpImage(current, saved)
}

func (info espBootInfo) backupImage(display string) (firmware.RunningImage, error) {
	if info.Mode != "application" || info.Version == "" || !firmware.ValidID(info.RunningSHA) || info.RunningSize <= 0 ||
		info.RunningSize > info.Capacity || (info.Trial != nil && *info.Trial) {
		return firmware.RunningImage{}, otaFailure("The device could not identify its confirmed running application for backup")
	}
	return firmware.RunningImage{UID: info.UID, Model: info.Model, DisplayVariant: display, Version: info.Version,
		Protocol: info.Protocol, SHA256: info.RunningSHA, Size: info.RunningSize, Bank: info.RunningBank,
		BootstrapSHA256: info.BootstrapSHA}, nil
}

func checkBackedUpImage(current, saved firmware.RunningImage) error {
	sameBank := current.Bank == nil && saved.Bank == nil || current.Bank != nil && saved.Bank != nil && *current.Bank == *saved.Bank
	if !sameBank || current.UID != saved.UID || current.Model != saved.Model || current.DisplayVariant != saved.DisplayVariant ||
		current.Version != saved.Version || current.Protocol != saved.Protocol || current.SHA256 != saved.SHA256 ||
		current.Size != saved.Size || current.WebSHA256 != saved.WebSHA256 || current.BootstrapSHA256 != saved.BootstrapSHA256 {
		return otaFailure("The running firmware changed after backup. Back up the current version before updating")
	}
	return nil
}
