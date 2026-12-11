package change_test

import (
	"errors"
	"testing"

	"github.com/eduard-alloy/plumbix/internal/change"
)

const azureURL = "https://dev.azure.com/o/p/_git/r"

// TestMergingPerHost (WU-085, A56): an Azure DevOps repository watches
// pull requests with Azure DevOps as the merger and no other; each host's
// merger is refused on the other; a plain git remote has no pull requests.
func TestMergingPerHost(t *testing.T) {
	s := newService(t)
	az, err := s.RegisterRepo(ctx, change.RepoInput{Host: "azuredevops", URL: azureURL, PullRequests: true})
	if err != nil || !az.PullRequests || az.Merger != change.MergerAzureDevOps {
		t.Fatalf("azure repo with pull requests = %+v, %v", az, err)
	}
	bad := []struct {
		in    change.RepoInput
		field string
	}{
		{change.RepoInput{Host: "azuredevops", URL: azureURL, PullRequests: true, Merger: "plumbix"}, "merger"},
		{change.RepoInput{Host: "azuredevops", URL: azureURL, PullRequests: true, Merger: "github"}, "merger"},
		{change.RepoInput{Host: "github", URL: "https://github.com/a/b", PullRequests: true, Merger: "azuredevops"}, "merger"},
		{change.RepoInput{Host: "git", URL: "/srv/app.git", Merger: "azuredevops"}, "merger"},
		{change.RepoInput{Host: "git", URL: "/srv/app.git", PullRequests: true}, "pull_requests"},
	}
	for _, tc := range bad {
		_, err := newService(t).RegisterRepo(ctx, tc.in)
		if _, ok := problems(t, err)[tc.field]; !ok {
			t.Errorf("%+v: problems %v, want one for %s", tc.in, problems(t, err), tc.field)
		}
	}
	off, err := s.SetRepoMerging(ctx, az.ID, false, "")
	if err != nil || off.PullRequests || off.Merger != change.MergerPlumbix {
		t.Fatalf("pull requests off = %+v, %v", off, err)
	}
	on, err := s.SetRepoMerging(ctx, az.ID, true, "")
	if err != nil || !on.PullRequests || on.Merger != change.MergerAzureDevOps {
		t.Fatalf("pull requests on again = %+v, %v", on, err)
	}
	if _, err := s.SetRepoMerging(ctx, az.ID, true, change.MergerPlumbix); problems(t, err)["merger"] == "" {
		t.Errorf("plumbix as the merger of Azure DevOps pull requests: %v", err)
	}
}

// TestAzureDevOpsChangesComeFromPullRequests (A56): on an Azure DevOps
// repository that watches pull requests a change is opened only by the
// intake; without pull requests the API door stays open.
func TestAzureDevOpsChangesComeFromPullRequests(t *testing.T) {
	s := newService(t)
	az, err := s.RegisterRepo(ctx, change.RepoInput{Host: "azuredevops", URL: azureURL, PullRequests: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(ctx, validChange(az.ID)); !errors.Is(err, change.ErrPullRequestRequired) {
		t.Fatalf("submission through the API: %v, want ErrPullRequestRequired", err)
	}
	in := validChange(az.ID)
	in.PullRequest = &change.PullRequestRef{Number: 4, URL: azureURL + "/pullrequest/4"}
	if _, err := s.Submit(ctx, in); err != nil {
		t.Fatalf("the intake's submission: %v", err)
	}
	if _, err := s.SetRepoMerging(ctx, az.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	other := validChange(az.ID)
	other.SourceBranch = "feature/other"
	if _, err := s.Submit(ctx, other); err != nil {
		t.Fatalf("submission without pull requests: %v", err)
	}
}
