package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/eduard-alloy/plumbix/internal/change"
	"github.com/eduard-alloy/plumbix/internal/engine"
	"github.com/eduard-alloy/plumbix/internal/gitops"
)

// MaxJSONBytes is the largest JSON request body the API accepts.
const MaxJSONBytes = 1 << 20

type changeHandlers struct {
	svc    *change.Service
	engine *engine.Engine // nil when validation isn't wired
	log    *slog.Logger
}

func registerChangeRoutes(mux *http.ServeMux, h *changeHandlers) {
	mux.HandleFunc("POST /api/v1/repos", h.createRepo)
	mux.HandleFunc("GET /api/v1/repos", h.listRepos)
	mux.HandleFunc("GET /api/v1/repos/{id}", h.showRepo)
	mux.HandleFunc("DELETE /api/v1/repos/{id}", h.removeRepo)
	mux.HandleFunc("POST /api/v1/changes", h.submit)
	mux.HandleFunc("GET /api/v1/changes", h.list)
	mux.HandleFunc("GET /api/v1/changes/{id}", h.get)
	mux.HandleFunc("POST /api/v1/changes/{id}/close", h.close)
	mux.HandleFunc("POST /api/v1/changes/{id}/approve", h.approve)
	mux.HandleFunc("POST /api/v1/changes/{id}/refresh", h.refresh)
	registerCriteriaSetRoutes(mux, h)
}

func (h *changeHandlers) createRepo(w http.ResponseWriter, r *http.Request) {
	var in change.RepoInput
	if !decodeJSON(w, r, &in) {
		return
	}
	repo, err := h.svc.RegisterRepo(r.Context(), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, repo)
}

// listRepos lists the live registrations, or with removed=true the
// tombstones of the removed ones (WU-067).
func (h *changeHandlers) listRepos(w http.ResponseWriter, r *http.Request) {
	wantRemoved := false
	if v := r.URL.Query().Get("removed"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "removed must be true or false")
			return
		}
		wantRemoved = b
	}
	if wantRemoved {
		removed, err := h.svc.ListRemovedRepos(r.Context())
		if err != nil {
			h.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"repos": removed})
		return
	}
	repos, err := h.svc.ListRepos(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

// showRepo is GET /repos/{id} (WU-067): the registration, or 410 Gone
// with its tombstone once removed, so a reader can still name the
// repository behind events recorded before; an id that never existed is
// 404.
func (h *changeHandlers) showRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := h.svc.GetRepo(r.Context(), id)
	if err == nil {
		writeJSON(w, http.StatusOK, repo)
		return
	}
	if !errors.Is(err, change.ErrNotFound) {
		h.fail(w, err)
		return
	}
	tombstone, terr := h.svc.RepoTombstone(r.Context(), id)
	if errors.Is(terr, change.ErrNotFound) {
		h.fail(w, err) // never registered: the plain not-found
		return
	}
	if terr != nil {
		h.fail(w, terr)
		return
	}
	writeJSON(w, http.StatusGone, tombstone)
}

// removeRepo retires a repository at a person's request (WU-065). The
// mirror on disk goes with it, best effort; the record stays.
func (h *changeHandlers) removeRepo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		By string `json:"by"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	repo, err := h.svc.GetRepo(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.svc.RemoveRepo(r.Context(), repo.ID, body.By); err != nil {
		h.fail(w, err)
		return
	}
	if h.engine != nil {
		if err := h.engine.RemoveMirror(repo); err != nil {
			h.log.Warn("repository removed, its mirror stays on disk", "repo", repo.ID, "err", err)
		}
	}
	h.log.Info("repository removed", "repo", repo.ID, "url", repo.URL, "by", strings.TrimSpace(body.By))
	w.WriteHeader(http.StatusNoContent)
}

func (h *changeHandlers) submit(w http.ResponseWriter, r *http.Request) {
	var in change.ChangeInput
	if !decodeJSON(w, r, &in) {
		return
	}
	// A note says why the pull-request intake refused a binding (WU-062);
	// a submission through the API has no such story to tell.
	for i := range in.AcceptanceCriteria {
		in.AcceptanceCriteria[i].Note = ""
	}
	c, err := h.svc.Submit(r.Context(), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	if h.engine != nil {
		if _, err := h.engine.Validate(r.Context(), c.ID); err != nil {
			h.log.Error("start validation", "change", c.ID, "err", err)
		} else if fresh, err := h.svc.Get(r.Context(), c.ID); err == nil {
			c = fresh
		}
	}
	writeJSON(w, http.StatusCreated, c)
}

func (h *changeHandlers) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	changes, err := h.svc.List(r.Context(), change.Filter{RepoID: q.Get("repo_id"), State: change.State(q.Get("state"))})
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"changes": changes})
}

func (h *changeHandlers) get(w http.ResponseWriter, r *http.Request) {
	c, err := h.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (h *changeHandlers) close(w http.ResponseWriter, r *http.Request) {
	c, err := h.svc.Close(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	// A run still going for the change ends with it (WU-071).
	if h.engine != nil {
		h.engine.CancelChangeRun(c.ID)
	}
	writeJSON(w, http.StatusOK, c)
}

// approveBody is a person's approval of a needs_human or escalated change.
type approveBody struct {
	Reason string `json:"reason"`
	// By names the person approving (WU-060): the API carries no identity
	// of its own, so the client says who.
	By string `json:"by"`
}

func (h *changeHandlers) approve(w http.ResponseWriter, r *http.Request) {
	if h.engine == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
		return
	}
	var body approveBody
	if !decodeJSON(w, r, &body) {
		return
	}
	c, err := h.engine.ApproveByPerson(r.Context(), r.PathValue("id"), change.Approver{By: body.By}, body.Reason)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// refresh brings the target branch into a branch Plumbix created and
// starts a new iteration (WU-022).
func (h *changeHandlers) refresh(w http.ResponseWriter, r *http.Request) {
	if h.engine == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
		return
	}
	c, err := h.engine.Refresh(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// fail maps service errors to HTTP responses.
func (h *changeHandlers) fail(w http.ResponseWriter, err error) {
	var inv *change.InvalidError
	switch {
	case errors.As(err, &inv):
		writeProblems(w, fmt.Sprintf("the request has %d problem(s)", len(inv.Problems)), inv.Problems)
	case errors.Is(err, change.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, change.ErrInvalidState):
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	case errors.Is(err, change.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, change.ErrCriteriaSetUsed):
		writeError(w, http.StatusConflict, "criteria_set_used", err.Error())
	case errors.Is(err, change.ErrCriteriaSetChanged):
		writeError(w, http.StatusConflict, "criteria_set_changed", err.Error())
	case errors.Is(err, change.ErrRepoBusy):
		writeError(w, http.StatusConflict, "repo_busy", err.Error())
	case errors.Is(err, engine.ErrSourceMoved):
		writeError(w, http.StatusConflict, "source_moved", err.Error())
	case errors.Is(err, engine.ErrTargetMoved):
		writeError(w, http.StatusConflict, "target_moved", err.Error())
	case errors.Is(err, engine.ErrAlreadyCurrent):
		writeError(w, http.StatusConflict, "already_current", err.Error())
	case errors.Is(err, engine.ErrNotPlumbixBranch):
		writeError(w, http.StatusConflict, "not_plumbix_branch", err.Error())
	case errors.Is(err, engine.ErrGitHubMerges):
		writeError(w, http.StatusConflict, "github_merges", err.Error())
	case errors.Is(err, engine.ErrAzureDevOpsMerges):
		writeError(w, http.StatusConflict, "azuredevops_merges", err.Error())
	case errors.Is(err, change.ErrPullRequestRequired):
		writeError(w, http.StatusConflict, "pull_request_required", err.Error())
	case errors.Is(err, gitops.ErrMergeConflict):
		writeError(w, http.StatusConflict, "merge_conflict", err.Error())
	case errors.Is(err, gitops.ErrPushRefused):
		writeError(w, http.StatusConflict, "push_refused", err.Error())
	case errors.Is(err, gitops.ErrPushRejected):
		writeError(w, http.StatusConflict, "push_rejected", err.Error())
	case errors.Is(err, gitops.ErrPushDenied):
		writeError(w, http.StatusConflict, "push_denied", err.Error())
	default:
		h.log.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// decodeJSON reads exactly one JSON object with no unknown fields into v.
// On failure it writes the error response and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxJSONBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("body must contain a single JSON object")
	}
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body is larger than 1 MiB")
	case errors.As(err, &typeErr):
		writeProblems(w, "the request has 1 problem(s)", []change.Problem{{Field: typeErr.Field, Message: "must be a " + typeErr.Type.String()}})
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		field := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
		writeProblems(w, "the request has 1 problem(s)", []change.Problem{{Field: field, Message: "unknown field"}})
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "request body is not valid JSON: "+err.Error())
	}
	return false
}
