package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// The factory logger opens and closes a session with the same program
// identity. Its positive create acknowledgment lets the dial start the
// already selected program. The Hub stores the brewer's original report.
type stockZSessionReport struct {
	SessionType     *int
	ZProgramId      *int
	RecipeID        *int32
	Name            string
	FirmwareVersion string
}

func (p stockZSessionReport) supportedProgram() bool {
	// A downloaded My Recipes program and the built-in rinse that the OEM
	// queues after brewing. Rinse has no recipe document or positive recipe ID.
	return (*p.SessionType == 6 && *p.ZProgramId == 24 && *p.RecipeID > 0) ||
		(*p.SessionType == 0 && *p.ZProgramId == 1 && *p.RecipeID == -1 && p.Name == "RINSE")
}

func (s *Server) stockZSyncSessionWire(w http.ResponseWriter, r *http.Request, uid, operation string, query url.Values) {
	logging := operation == "ZSessionLog"
	closing := operation == "ZSession" && r.Method == http.MethodPut
	if !closing && r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var sessionID int32
	if closing {
		id := query.Get("id")
		n, err := strconv.ParseInt(id, 10, 32)
		if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
			http.Error(w, "invalid stock Z session ID", http.StatusBadRequest)
			return
		}
		sessionID = int32(n)
	} else if query.Has("id") {
		http.Error(w, "unexpected stock Z session ID", http.StatusBadRequest)
		return
	}
	machine, err := s.stockZSyncForWire(uid)
	if err != nil {
		s.storeError(w, err)
		return
	}
	var raw json.RawMessage
	if !stockZSyncDecode(w, r, &raw) {
		return
	}
	if logging {
		var sample struct {
			ZSessionID       int32
			SecondsRemaining *uint32
		}
		// The firmware may send null sensors or a null step name. Retain them
		// and the wire units exactly as received.
		if json.Unmarshal(raw, &sample) != nil || sample.ZSessionID <= 0 || sample.SecondsRemaining == nil {
			http.Error(w, "invalid stock Z sample", http.StatusBadRequest)
			return
		}
		err = s.stockZSessionLog(machine, sample.ZSessionID, raw)
	} else {
		var report stockZSessionReport
		if json.Unmarshal(raw, &report) != nil || report.SessionType == nil || report.ZProgramId == nil ||
			report.RecipeID == nil || report.Name == "" || report.FirmwareVersion == "" {
			http.Error(w, "invalid stock Z session report", http.StatusBadRequest)
			return
		}
		if report.FirmwareVersion != machine.Firmware || !report.supportedProgram() {
			http.Error(w, "unsupported stock Z firmware or program", http.StatusUnprocessableEntity)
			return
		}
		if closing {
			err = s.stockZSessionEnd(machine, sessionID, *report.RecipeID, report.Name, raw)
		} else {
			sessionID, err = s.stockZSessionCreate(machine, *report.RecipeID, report.Name, raw)
		}
	}
	if err != nil {
		s.storeError(w, err)
		return
	}
	if !logging && !closing {
		stockZSyncReply(w, stockZSyncEncode(map[string]int32{"ID": sessionID}))
		return
	}
	// All three successes have a fixed JSON body shorter than the session
	// logger's separate 1024-byte buffer. Close and log ignore the body.
	stockZSyncReply(w, []byte("{}"))
}
