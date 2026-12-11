package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/eduard-alloy/plumbix/internal/change"
)

// The pull-request calls of the Azure DevOps gate (WU-085). The adapter
// answers in the shapes the pull-request package already works with,
// which are GitHub's: an Azure DevOps pull request is translated here, so
// intake, publishing and landing stay one code path for both hosts.
//
// This first slice reads pull requests and abandons one. Verdict
// publishing (WU-086) and the hold, votes and completion details (WU-087)
// answer ErrNotSupported or "unknown" until they are built.

// ErrNotSupported means the host's adapter does not make this call yet.
var ErrNotSupported = errors.New("not supported on this host yet")

// azurePageSize is how many pull requests one listing call asks for;
// azureMaxPages bounds a listing at a thousand, as on GitHub.
const (
	azurePageSize = 100
	azureMaxPages = 10
)

var (
	azureDevURL = regexp.MustCompile(`^https://dev\.azure\.com/([^/\s]+)/([^/\s]+)/_git/([^/\s]+)$`)
	azureVSURL  = regexp.MustCompile(`^https://([A-Za-z0-9-]+)\.visualstudio\.com/([^/\s]+)/_git/([^/\s]+)$`)
)

// azurePath is the REST path of a registered repository,
// /{org}/{project}/_apis/git/repositories/{repo}, from either URL form.
// The segments stay percent-encoded as the registered URL has them.
func azurePath(repoURL string) (string, error) {
	m := azureDevURL.FindStringSubmatch(repoURL)
	if m == nil {
		m = azureVSURL.FindStringSubmatch(repoURL)
	}
	if m == nil {
		return "", fmt.Errorf("%s is not an Azure DevOps repository URL", repoURL)
	}
	return fmt.Sprintf("/%s/%s/_apis/git/repositories/%s", m[1], m[2], m[3]), nil
}

// azureIdentity is a person or service as Azure DevOps names one.
type azureIdentity struct {
	UniqueName  string `json:"uniqueName"`
	DisplayName string `json:"displayName"`
}

func (i *azureIdentity) actor() *Actor {
	if i == nil {
		return nil
	}
	login := i.UniqueName
	if login == "" {
		login = i.DisplayName
	}
	return &Actor{Login: login, Type: "User"}
}

type azureCommit struct {
	CommitID string `json:"commitId"`
}

type azureRepository struct {
	Name    string `json:"name"`
	Project struct {
		Name string `json:"name"`
	} `json:"project"`
}

func (r azureRepository) fullName() string { return r.Project.Name + "/" + r.Name }

// azurePullRequest is the part of Azure DevOps' pull request Plumbix
// reads.
type azurePullRequest struct {
	ID          int             `json:"pullRequestId"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Status      string          `json:"status"` // active, abandoned, completed
	IsDraft     bool            `json:"isDraft"`
	CreatedBy   *azureIdentity  `json:"createdBy"`
	ClosedBy    *azureIdentity  `json:"closedBy"`
	ClosedDate  *time.Time      `json:"closedDate"`
	Source      string          `json:"sourceRefName"`
	Target      string          `json:"targetRefName"`
	SourceHead  azureCommit     `json:"lastMergeSourceCommit"`
	TargetHead  azureCommit     `json:"lastMergeTargetCommit"`
	MergeCommit azureCommit     `json:"lastMergeCommit"`
	Repository  azureRepository `json:"repository"`
	ForkSource  *struct {
		Repository azureRepository `json:"repository"`
	} `json:"forkSource"`
}

const azureStatusActive, azureStatusCompleted = "active", "completed"

// pullRequest translates one Azure DevOps pull request.
func (p azurePullRequest) pullRequest(repo change.Repo) PullRequest {
	out := PullRequest{Number: p.ID, URL: fmt.Sprintf("%s/pullrequest/%d", repo.URL, p.ID), Title: p.Title, Body: p.Description, State: "closed", Draft: p.IsDraft}
	if p.Status == azureStatusActive {
		out.State = "open"
	}
	if a := p.CreatedBy.actor(); a != nil {
		out.Author = *a
	}
	out.Head.Branch, out.Head.SHA = strings.TrimPrefix(p.Source, "refs/heads/"), p.SourceHead.CommitID
	out.Base.Branch, out.Base.SHA = strings.TrimPrefix(p.Target, "refs/heads/"), p.TargetHead.CommitID
	out.Base.Repo.FullName = p.Repository.fullName()
	out.Head.Repo.FullName = out.Base.Repo.FullName
	if p.ForkSource != nil {
		out.Head.Repo.FullName = p.ForkSource.Repository.fullName()
	}
	if p.Status == azureStatusCompleted {
		out.Merged, out.MergedAt, out.MergeCommitSHA, out.MergedBy = true, p.ClosedDate, p.MergeCommit.CommitID, p.ClosedBy.actor()
	}
	return out
}

// ListPullRequests lists the repository's pull requests: active ones for
// "open", every other one for "closed".
func (a *AzureDevOps) ListPullRequests(ctx context.Context, repo change.Repo, state string) ([]PullRequest, error) {
	status := "all"
	if state == "open" {
		status = azureStatusActive
	}
	var all []PullRequest
	for page := 0; page < azureMaxPages; page++ {
		var list struct {
			Value []azurePullRequest `json:"value"`
		}
		query := fmt.Sprintf("searchCriteria.status=%s&$top=%d&$skip=%d", status, azurePageSize, page*azurePageSize)
		if err := a.rest(ctx, repo, http.MethodGet, "/pullrequests", query, nil, &list); err != nil {
			return nil, err
		}
		for _, p := range list.Value {
			if pr := p.pullRequest(repo); pr.State == state {
				all = append(all, pr)
			}
		}
		if len(list.Value) < azurePageSize {
			break
		}
	}
	return all, nil
}

// GetPullRequest reads one pull request; a completed one comes with the
// number of its commits, which the merge record needs to tell a rebase
// from a squash.
func (a *AzureDevOps) GetPullRequest(ctx context.Context, repo change.Repo, number int) (PullRequest, error) {
	var p azurePullRequest
	if err := a.rest(ctx, repo, http.MethodGet, fmt.Sprintf("/pullrequests/%d", number), "", nil, &p); err != nil {
		return PullRequest{}, err
	}
	if p.ID != number {
		return PullRequest{}, fmt.Errorf("Azure DevOps did not describe pull request %d", number)
	}
	pr := p.pullRequest(repo)
	if pr.Merged {
		var commits struct {
			Value []azureCommit `json:"value"`
		}
		if err := a.rest(ctx, repo, http.MethodGet, fmt.Sprintf("/pullrequests/%d/commits", number), "$top=1000", nil, &commits); err != nil {
			return PullRequest{}, err
		}
		pr.Commits = len(commits.Value)
	}
	return pr, nil
}

// ClosePullRequest abandons the pull request, Azure DevOps' word for
// closing one without merging it.
func (a *AzureDevOps) ClosePullRequest(ctx context.Context, repo change.Repo, number int) error {
	return a.rest(ctx, repo, http.MethodPatch, fmt.Sprintf("/pullrequests/%d", number), "", map[string]string{"status": "abandoned"}, nil)
}

// ListReviews answers none: votes are read with the hold (WU-087), so
// until then no vote approves a change.
func (a *AzureDevOps) ListReviews(context.Context, change.Repo, int) ([]Review, error) {
	return nil, nil
}

// PullRequestTimeline answers none: auto-complete is read from the pull
// request itself (WU-087).
func (a *AzureDevOps) PullRequestTimeline(context.Context, change.Repo, int) ([]TimelineEvent, error) {
	return nil, nil
}

// RequiredChecks answers unknown until the branch policies are read
// (WU-087), so no alert claims the gate is not required.
func (a *AzureDevOps) RequiredChecks(context.Context, change.Repo, string) ([]string, bool, error) {
	return nil, false, nil
}

// CreateCheckRun is the verdict's way onto the pull request (WU-086).
func (a *AzureDevOps) CreateCheckRun(context.Context, change.Repo, CheckRun) (int64, error) {
	return 0, fmt.Errorf("post a status on Azure DevOps: %w", ErrNotSupported)
}

// UpdateCheckRun: see CreateCheckRun.
func (a *AzureDevOps) UpdateCheckRun(context.Context, change.Repo, int64, CheckRun) error {
	return fmt.Errorf("update a status on Azure DevOps: %w", ErrNotSupported)
}

// CommentOnPullRequest comes with the verdict thread (WU-086).
func (a *AzureDevOps) CommentOnPullRequest(context.Context, change.Repo, int, string) error {
	return fmt.Errorf("comment on an Azure DevOps pull request: %w", ErrNotSupported)
}

// rest makes one authenticated call under the repository's REST path.
// query is added before the api-version every call carries.
func (a *AzureDevOps) rest(ctx context.Context, repo change.Repo, method, path, query string, in, out any) error {
	root, err := azurePath(repo.URL)
	if err != nil {
		return err
	}
	token := tokenFor(repo, a.Token, a.RepoTokens)
	if token == "" {
		return errNoToken
	}
	base := a.APIBase
	if base == "" {
		base = azureDevOpsAPI
	}
	if query != "" {
		query += "&"
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+root+path+"?"+query+"api-version="+azureDevOpsAPIVer, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(":"+token)))
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := apiClient.Do(req)
	if err != nil {
		return fmt.Errorf("Azure DevOps %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch {
	case resp.StatusCode == http.StatusNonAuthoritativeInfo || resp.StatusCode == http.StatusUnauthorized:
		// Azure DevOps answers a bad token with a sign-in page (203).
		return errors.New("Azure DevOps rejected the token")
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return &StatusError{Status: resp.StatusCode, Path: method + " " + path, Host: "Azure DevOps"}
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("Azure DevOps %s %s: decode: %w", method, path, err)
	}
	return nil
}
