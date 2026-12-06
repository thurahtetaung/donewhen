package api

import "net/http"

// handleListBlocked lists every Blocked issue with why it is blocked, oldest
// first: the Blocked page.
func (s *Server) handleListBlocked(w http.ResponseWriter, r *http.Request) {
	visible, err := s.linkWorkspaces(r)
	if handleStoreErr(w, err) {
		return
	}
	items, err := s.store.ListBlocked(r.Context(), ws(r), visible...)
	if handleStoreErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, orEmpty(items))
}
