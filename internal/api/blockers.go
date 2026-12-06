package api

import (
	"net/http"

	"github.com/johnreginald/donewhen/internal/auth"
	"github.com/johnreginald/donewhen/internal/store"
)

type relationReq struct {
	BlockedBy  []string `json:"blockedBy"`
	References []string `json:"references"`
}

func (s *Server) linkWorkspaces(r *http.Request) ([]string, error) {
	user, _ := auth.UserFrom(r.Context())
	members, err := s.auth.ReachableWorkspaces(r.Context(), user.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(members))
	for _, member := range members {
		ids = append(ids, member.ID)
	}
	return ids, nil
}

func (s *Server) relationInput(r *http.Request, req relationReq) (store.IssueRelationsInput, error) {
	in := store.IssueRelationsInput{BlockedBy: req.BlockedBy, References: req.References}
	if req.BlockedBy == nil && req.References == nil {
		return in, nil
	}
	ids, err := s.linkWorkspaces(r)
	in.LinkWorkspaceIDs = ids
	return in, err
}

func (s *Server) handleGetBlockers(w http.ResponseWriter, r *http.Request) {
	is, err := s.resolveIssue(r, r.PathValue("id"))
	if handleStoreErr(w, err) {
		return
	}
	s.writeRelations(w, r, is.ID)
}

func (s *Server) writeRelations(w http.ResponseWriter, r *http.Request, issueID string) {
	visible, err := s.linkWorkspaces(r)
	if handleStoreErr(w, err) {
		return
	}
	relations, err := s.store.IssueRelations(r.Context(), ws(r), issueID, visible)
	if handleStoreErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, relations)
}

// handleSetBlockers replaces the tickets that block one ticket.
func (s *Server) handleSetBlockers(w http.ResponseWriter, r *http.Request) {
	var body relationReq
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	is, err := s.resolveIssue(r, r.PathValue("id"))
	if handleStoreErr(w, err) {
		return
	}
	if body.BlockedBy == nil {
		body.BlockedBy = []string{}
	}
	in, err := s.relationInput(r, relationReq{BlockedBy: body.BlockedBy})
	if handleStoreErr(w, err) {
		return
	}
	if _, err := s.svc.UpdateIssue(r.Context(), ws(r), is.ID, store.IssuePatch{IssueRelationsInput: in}, auth.ActorFrom(r.Context())); handleStoreErr(w, err) {
		return
	}
	s.writeRelations(w, r, is.ID)
}

func (s *Server) handleListBlockLinks(w http.ResponseWriter, r *http.Request) {
	visible, err := s.linkWorkspaces(r)
	if handleStoreErr(w, err) {
		return
	}
	links, err := s.store.ListBlockLinks(r.Context(), ws(r), visible...)
	if handleStoreErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, links)
}

func (s *Server) handleResolveIssueLinks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Keys []string `json:"keys"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	visible, err := s.linkWorkspaces(r)
	if handleStoreErr(w, err) {
		return
	}
	links, err := s.store.ResolveIssueLinks(r.Context(), ws(r), req.Keys, visible)
	if handleStoreErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, links)
}
