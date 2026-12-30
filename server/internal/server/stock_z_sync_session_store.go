package server

import "encoding/json"

func (s *Server) stockZSessionActive(m stockZSyncMachine) (bool, error) {
	return s.db.StockZSessionActive(m.UID, m.EnrollmentID)
}

func (s *Server) stockZSessionCreate(m stockZSyncMachine, recipeID int32, name string, report json.RawMessage) (int32, error) {
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	return s.db.StartStockZSession(m.UID, m.EnrollmentID, recipeID, name, report)
}

func (s *Server) stockZSessionLog(m stockZSyncMachine, sessionID int32, report json.RawMessage) error {
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	return s.db.ReportStockZSession(m.UID, m.EnrollmentID, sessionID, 0, "", report, false)
}

func (s *Server) stockZSessionEnd(m stockZSyncMachine, sessionID, recipeID int32, name string, report json.RawMessage) error {
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	return s.db.ReportStockZSession(m.UID, m.EnrollmentID, sessionID, recipeID, name, report, true)
}
