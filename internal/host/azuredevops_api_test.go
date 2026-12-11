package host

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eduard-alloy/plumbix/internal/change"
)

var azureRepo = change.Repo{ID: "r_azure0000001", Host: change.HostAzureDevOps, URL: "https://dev.azure.com/org/Easy%20Claim/_git/Easy%20Claim"}

// fakeAzure answers Azure DevOps REST calls from a table by method and
// path plus, when the table has one, the status filter of a listing.
func fakeAzure(t *testing.T) *restServer {
	t.Helper()
	s := &restServer{answers: map[string]string{}, status: map[string]int{}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(":tok"))
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			// Azure DevOps answers a bad token with a sign-in page.
			w.WriteHeader(http.StatusNonAuthoritativeInfo)
			return
		}
		if r.URL.Query().Get("api-version") != azureDevOpsAPIVer {
			http.Error(w, "no api-version", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.got = append(s.got, recorded{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, string(body)})
		key := r.Method + " " + r.URL.EscapedPath()
		if st, ok := s.status[key]; ok {
			w.WriteHeader(st)
		}
		if a, ok := s.answers[key+"?"+r.URL.Query().Get("searchCriteria.status")+"&"+r.URL.Query().Get("$skip")]; ok {
			_, _ = w.Write([]byte(a))
			return
		}
		_, _ = w.Write([]byte(s.answers[key]))
	}))
	t.Cleanup(s.Close)
	return s
}

const azurePRs = "/org/Easy%20Claim/_apis/git/repositories/Easy%20Claim/pullrequests"

// TestAzureDevOpsPullRequests (WU-085): active pull requests are listed
// and one is read, each mapped to the shape the pull-request package
// already works with.
func TestAzureDevOpsPullRequests(t *testing.T) {
	srv := fakeAzure(t)
	srv.answers["GET "+azurePRs+"?active&0"] = `{"count":2,"value":[
	  {"pullRequestId":12,"title":"Add retries","description":"Retry uploads.","status":"active","isDraft":true,
	   "createdBy":{"uniqueName":"ana@example.com","displayName":"Ana"},
	   "sourceRefName":"refs/heads/feature/retries","targetRefName":"refs/heads/main",
	   "lastMergeSourceCommit":{"commitId":"h1"},"lastMergeTargetCommit":{"commitId":"m1"},
	   "repository":{"name":"Easy Claim","project":{"name":"Easy Claim"}}},
	  {"pullRequestId":13,"title":"From a fork","status":"active",
	   "createdBy":{"uniqueName":"guest@example.com"},
	   "sourceRefName":"refs/heads/patch","targetRefName":"refs/heads/main",
	   "lastMergeSourceCommit":{"commitId":"f1"},
	   "repository":{"name":"Easy Claim","project":{"name":"Easy Claim"}},
	   "forkSource":{"repository":{"name":"Easy Claim.guest","project":{"name":"Easy Claim"}}}}]}`
	srv.answers["GET "+azurePRs+"/14"] = `{"pullRequestId":14,"title":"Done","description":"D","status":"completed",
	   "createdBy":{"uniqueName":"ana@example.com"},"closedBy":{"uniqueName":"ben@example.com"},"closedDate":"2026-12-11T10:00:00Z",
	   "sourceRefName":"refs/heads/done","targetRefName":"refs/heads/main",
	   "lastMergeSourceCommit":{"commitId":"h4"},"lastMergeTargetCommit":{"commitId":"m4"},"lastMergeCommit":{"commitId":"mc"},
	   "repository":{"name":"Easy Claim","project":{"name":"Easy Claim"}}}`
	srv.answers["GET "+azurePRs+"/14/commits"] = `{"count":3,"value":[{"commitId":"a"},{"commitId":"b"},{"commitId":"c"}]}`
	srv.answers["GET "+azurePRs+"/15"] = `{"pullRequestId":15,"title":"Dropped","status":"abandoned","createdBy":{"uniqueName":"ana@example.com"},
	   "sourceRefName":"refs/heads/dropped","targetRefName":"refs/heads/main","repository":{"name":"Easy Claim","project":{"name":"Easy Claim"}}}`
	a := &AzureDevOps{Token: "tok", APIBase: srv.URL}
	ctx := context.Background()

	prs, err := a.ListPullRequests(ctx, azureRepo, "open")
	if err != nil || len(prs) != 2 {
		t.Fatalf("prs = %+v, %v", prs, err)
	}
	p := prs[0]
	if p.Number != 12 || p.URL != azureRepo.URL+"/pullrequest/12" || p.Title != "Add retries" || p.Body != "Retry uploads." || p.State != "open" || !p.Draft ||
		p.Author.Login != "ana@example.com" || p.Author.Type != "User" || p.Head.Branch != "feature/retries" || p.Head.SHA != "h1" || p.Base.Branch != "main" || p.Base.SHA != "m1" ||
		p.Merged || p.MergedAt != nil || p.Head.Repo.FullName != p.Base.Repo.FullName || p.Base.Repo.FullName == "" {
		t.Errorf("pull request = %+v", p)
	}
	if f := prs[1]; f.Head.Repo.FullName == f.Base.Repo.FullName || f.Head.Repo.FullName == "" {
		t.Errorf("a fork's head repository reads as the base: %+v", f)
	}
	if q := srv.got[0].Query; !strings.Contains(q, "searchCriteria.status=active") || !strings.Contains(q, "$top=100") {
		t.Errorf("query = %s", q)
	}

	done, err := a.GetPullRequest(ctx, azureRepo, 14)
	if err != nil || done.State != "closed" || !done.Merged || done.MergedAt == nil || done.MergeCommitSHA != "mc" || done.MergedBy == nil || done.MergedBy.Login != "ben@example.com" || done.Commits != 3 || done.Head.SHA != "h4" {
		t.Fatalf("completed = %+v, %v", done, err)
	}
	dropped, err := a.GetPullRequest(ctx, azureRepo, 15)
	if err != nil || dropped.State != "closed" || dropped.Merged || dropped.MergedAt != nil {
		t.Fatalf("abandoned = %+v, %v", dropped, err)
	}
	// An empty answer is not a pull request.
	if _, err := a.GetPullRequest(ctx, azureRepo, 99); err == nil {
		t.Error("a pull request Azure DevOps did not describe was returned")
	}
	srv.status["GET "+azurePRs+"/98"] = http.StatusNotFound
	var se *StatusError
	if _, err := a.GetPullRequest(ctx, azureRepo, 98); !errors.As(err, &se) || se.Status != http.StatusNotFound || !strings.Contains(err.Error(), "Azure DevOps") {
		t.Errorf("missing pull request: %v", err)
	}
}

// TestAzureDevOpsListsEveryPage: a full page asks for the next one.
func TestAzureDevOpsListsEveryPage(t *testing.T) {
	srv := fakeAzure(t)
	one := `{"pullRequestId":%d,"status":"active","sourceRefName":"refs/heads/b","targetRefName":"refs/heads/main","repository":{"name":"r","project":{"name":"p"}}}`
	var page []string
	for i := 1; i <= azurePageSize; i++ {
		page = append(page, strings.Replace(one, "%d", "1", 1))
	}
	srv.answers["GET "+azurePRs+"?active&0"] = `{"value":[` + strings.Join(page, ",") + `]}`
	srv.answers["GET "+azurePRs+"?active&100"] = `{"value":[` + strings.Replace(one, "%d", "2", 1) + `]}`
	a := &AzureDevOps{Token: "tok", APIBase: srv.URL}
	prs, err := a.ListPullRequests(context.Background(), azureRepo, "open")
	if err != nil || len(prs) != azurePageSize+1 || len(srv.got) != 2 {
		t.Fatalf("%d pull requests in %d calls, %v", len(prs), len(srv.got), err)
	}
}

// TestAzureDevOpsRefusals: a rejected token is said plainly, a missing
// one is not sent, and what the gate does not do on this host yet answers
// ErrNotSupported rather than pretending.
func TestAzureDevOpsRefusals(t *testing.T) {
	srv := fakeAzure(t)
	ctx := context.Background()
	if _, err := (&AzureDevOps{Token: "wrong", APIBase: srv.URL}).ListPullRequests(ctx, azureRepo, "open"); err == nil || !strings.Contains(err.Error(), "rejected the token") {
		t.Errorf("bad token: %v", err)
	}
	if _, err := (&AzureDevOps{APIBase: srv.URL}).ListPullRequests(ctx, azureRepo, "open"); err == nil || len(srv.got) != 0 {
		t.Errorf("no token: %v after %d calls", err, len(srv.got))
	}
	a := &AzureDevOps{Token: "tok", APIBase: srv.URL}
	if _, err := a.CreateCheckRun(ctx, azureRepo, CheckRun{Name: "plumbix/gate"}); !errors.Is(err, ErrNotSupported) {
		t.Errorf("check run: %v", err)
	}
	if err := a.CommentOnPullRequest(ctx, azureRepo, 12, "x"); !errors.Is(err, ErrNotSupported) {
		t.Errorf("comment: %v", err)
	}
	if contexts, known, err := a.RequiredChecks(ctx, azureRepo, "main"); err != nil || known || contexts != nil {
		t.Errorf("required checks = %v, %v, %v; want unknown", contexts, known, err)
	}
	if err := a.ClosePullRequest(ctx, azureRepo, 12); err != nil {
		t.Fatalf("abandon: %v", err)
	}
	last := srv.got[len(srv.got)-1]
	if last.Method != http.MethodPatch || last.Path != azurePRs+"/12" || !strings.Contains(last.Body, `"abandoned"`) {
		t.Errorf("abandon call = %+v", last)
	}
	if _, err := a.ListPullRequests(ctx, change.Repo{Host: change.HostAzureDevOps, URL: "https://org.visualstudio.com/proj/_git/repo"}, "open"); err != nil {
		t.Errorf("visualstudio.com form: %v", err)
	} else if got := srv.got[len(srv.got)-1].Path; got != "/org/proj/_apis/git/repositories/repo/pullrequests" {
		t.Errorf("visualstudio.com path = %s", got)
	}
}
