package firmware

import (
	_ "embed"
	"encoding/json"
	"slices"
	"sync"
)

// HistoricalRelease pins the canonical repository revision that served the ZIP.
// SourceCommit in Release identifies the firmware source used to build it.
type HistoricalRelease struct {
	Release
	CatalogCommit string `json:"catalog_commit"`
	Bank1SHA256   string `json:"bank1_sha256,omitempty"`
	Bank1Bytes    int    `json:"bank1_bytes,omitempty"`
}

//go:embed historical_backup_releases.json
var backupHistoryJSON []byte

var backupHistory = sync.OnceValue(func() []HistoricalRelease {
	var records []HistoricalRelease
	if err := json.Unmarshal(backupHistoryJSON, &records); err != nil {
		panic("invalid embedded firmware backup index: " + err.Error())
	}
	return records
})

// HistoricalBackupReleases returns previously published application identities
// for matching the running firmware during an owner-requested backup. Normal
// updates and downloads continue to use the configured live release catalog.
func HistoricalBackupReleases() []HistoricalRelease {
	return slices.Clone(backupHistory())
}
