package host

import (
	"context"
	"os"
	"testing"

	"github.com/eduard-alloy/plumbix/internal/change"
)

// TestLiveAzureDevOpsPullRequests is the read-only probe of WU-085: with
// PLUMBIX_LIVE_AZURE_URL (a registered repository URL) and
// PLUMBIX_LIVE_AZURE_TOKEN set, it lists the real repository's pull
// requests through the adapter and reports which fields Azure DevOps
// fills, without printing titles, names or commits. It changes nothing
// on the host. Skipped otherwise.
func TestLiveAzureDevOpsPullRequests(t *testing.T) {
	url, token := os.Getenv("PLUMBIX_LIVE_AZURE_URL"), os.Getenv("PLUMBIX_LIVE_AZURE_TOKEN")
	if url == "" || token == "" {
		t.Skip("set PLUMBIX_LIVE_AZURE_URL and PLUMBIX_LIVE_AZURE_TOKEN to probe a real repository")
	}
	a := &AzureDevOps{Token: token}
	repo := change.Repo{Host: change.HostAzureDevOps, URL: url}
	ctx := context.Background()
	for _, state := range []string{"open", "closed"} {
		prs, err := a.ListPullRequests(ctx, repo, state)
		if err != nil {
			t.Fatalf("list %s: %v", state, err)
		}
		t.Logf("%s: %d pull requests", state, len(prs))
		var head, base, author, sameRepo, draft, merged, mergedWho, mergeCommit int
		firstMerged := 0
		for _, p := range prs {
			if p.Number == 0 || p.Head.Branch == "" || p.Base.Branch == "" || p.State != state {
				t.Errorf("pull request %d is missing its number, branches or state", p.Number)
			}
			head += count(p.Head.SHA != "")
			base += count(p.Base.SHA != "")
			author += count(p.Author.Login != "")
			sameRepo += count(p.Head.Repo.FullName != "" && p.Head.Repo.FullName == p.Base.Repo.FullName)
			draft += count(p.Draft)
			merged += count(p.Merged)
			mergedWho += count(p.MergedBy != nil && p.MergedBy.Login != "")
			mergeCommit += count(p.MergeCommitSHA != "")
			if p.Merged && firstMerged == 0 {
				firstMerged = p.Number
			}
		}
		t.Logf("%s: head sha %d, base sha %d, author %d, same repository %d, draft %d, merged %d (by named %d, merge commit %d)", state, head, base, author, sameRepo, draft, merged, mergedWho, mergeCommit)
		if firstMerged != 0 {
			one, err := a.GetPullRequest(ctx, repo, firstMerged)
			if err != nil {
				t.Fatalf("read a completed pull request: %v", err)
			}
			t.Logf("a completed pull request read alone: commits %d, merged at set %v, merge commit set %v, merged by named %v", one.Commits, one.MergedAt != nil, one.MergeCommitSHA != "", one.MergedBy != nil && one.MergedBy.Login != "")
		}
	}
}

func count(b bool) int {
	if b {
		return 1
	}
	return 0
}
