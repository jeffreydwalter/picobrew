package firmware

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"testing"
)

func TestHistoricalBackupIdentities(t *testing.T) {
	records := HistoricalBackupReleases()
	seen := map[string]bool{}
	wanted := map[string]bool{
		// Last public Z and Still applications before the Z networking changes.
		"7c4c5f6c27615c01429bf54d9d087a1e7278dcbecdb7f5a9b5a8024ff7b53f1d": false,
		"c1ef2788365d145a98c07ca1c6a98720133ef240444a2955c0713952df88a444": false,
	}
	models := map[string]bool{}
	for _, r := range records {
		if !ValidCommit(r.CatalogCommit) || !r.valid() || !r.WirelessPackage() || seen[r.ArchiveSHA256] {
			t.Fatalf("invalid or duplicate backup pin for %s in %s", r.Model, r.CatalogCommit)
		}
		if r.SupportsFermOTA() && (!ValidID(r.Bank1SHA256) || r.Bank1Bytes <= 0 || r.Bank1Bytes > FermBankLimit) {
			t.Fatalf("missing bank-one identity for %s", r.ArchiveSHA256)
		}
		seen[r.ArchiveSHA256] = true
		if _, ok := wanted[r.BinarySHA256]; ok {
			wanted[r.BinarySHA256] = true
		}
		models[fmt.Sprintf("%s/%s/%s", r.Model, r.DisplayVariant, r.FirmwareVersion)] = true
	}
	for hash, found := range wanted {
		if !found {
			t.Errorf("missing original public firmware %s", hash)
		}
	}
	for _, model := range []string{"pico-s//1.3.10", "pico-pro//1.3.10", "pico-c/ssd1325/1.3.0", "pico-c/ssd1309/1.3.0", "picoferm//1.0.0"} {
		if !models[model] {
			t.Errorf("missing historical backup record %s", model)
		}
	}
}

func TestHistoricalBackupArchiveContents(t *testing.T) {
	// Source-only/standalone Hub builds and shallow CI clones deliberately do
	// not include historical firmware. Release qualification can use a full
	// checkout to verify every pin offline with the real package reader.
	gitRoot := os.Getenv("PICO_FIRMWARE_HISTORY_GIT")
	if gitRoot == "" {
		t.Skip("set PICO_FIRMWARE_HISTORY_GIT to a full repository to validate historical archives")
	}
	for _, r := range HistoricalBackupReleases() {
		t.Run(r.Model+"-"+r.ArchiveSHA256[:12], func(t *testing.T) {
			p := path.Join("firmware", r.ModelFamily, "modified/releases", r.Model, r.DisplayVariant, r.FirmwareVersion+".zip")
			data, err := exec.Command("git", "-C", gitRoot, "show", r.CatalogCommit+":"+p).Output()
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidateRelease(data, r.Release); err != nil {
				t.Fatal(err)
			}
			if r.SupportsFermOTA() {
				pkg, err := ReadPicoFermUpdate(data, r.Candidate)
				if err != nil {
					t.Fatal(err)
				}
				bank := pkg.PicoFerm.Banks[1]
				if bank.SHA256 != r.Bank1SHA256 || bank.Size != r.Bank1Bytes {
					t.Fatal("bank-one identity differs from the pinned package")
				}
			}
		})
	}
}
