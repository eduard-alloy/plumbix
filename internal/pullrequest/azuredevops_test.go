package pullrequest

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eduard-alloy/plumbix/internal/alert"
	"github.com/eduard-alloy/plumbix/internal/change"
	"github.com/eduard-alloy/plumbix/internal/events"
	"github.com/eduard-alloy/plumbix/internal/host"
	"github.com/eduard-alloy/plumbix/internal/run"
)

const azureRepoURL = "https://dev.azure.com/o/p/_git/r"

// azurePR is an active pull request as the Azure DevOps adapter hands it
// over: the author by unique name, both sides in one repository.
func azurePR(n int, title, body string) host.PullRequest {
	p := host.PullRequest{Number: n, URL: fmt.Sprintf("%s/pullrequest/%d", azureRepoURL, n), Title: title, Body: body, State: "open", Author: host.Actor{Login: "ana@example.com", Type: "User"}}
	p.Head.Branch, p.Head.SHA, p.Head.Repo.FullName = fmt.Sprintf("feat-%d", n), "h1", "p/r"
	p.Base.Branch, p.Base.SHA, p.Base.Repo.FullName = "main", "m1", "p/r"
	return p
}

// TestAzureDevOpsIntake (WU-085): an Azure DevOps repository's active
// pull requests become changes through the same sync as GitHub's: the
// description is the intent and carries the criteria, a draft is taken,
// a fork is not, an edit is followed, an abandoned pull request closes
// its change and a completed one is recorded as Azure DevOps' merge.
func TestAzureDevOpsIntake(t *testing.T) {
	h := newHarnessOn(t, change.HostAzureDevOps, azureRepoURL)
	if h.repo.Merger != change.MergerAzureDevOps {
		t.Fatalf("merger = %q", h.repo.Merger)
	}
	h.gh.known = false // branch policies are not read yet (WU-087)
	h.gh.prs[1] = azurePR(1, "Add retries", "Retry flaky uploads.\n\n## Acceptance criteria\n- Uploads retry three times\n- Docs mention retries\n")
	draft := azurePR(2, "Work in progress", "Not ready.")
	draft.Draft = true
	h.gh.prs[2] = draft
	fork := azurePR(3, "From a fork", "x")
	fork.Head.Repo.FullName = "p/r.guest"
	h.gh.prs[3] = fork

	if err := h.s.Sync(ctx, h.repo); err != nil {
		t.Fatal(err)
	}
	c1, err := h.db.ChangeByPullRequest(ctx, h.repo.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if c1.SourceBranch != "feat-1" || c1.TargetBranch != "main" || c1.Title != "Add retries" || !strings.HasPrefix(c1.Intent, "Retry flaky uploads.") || c1.SubmittedBy != "ana@example.com" ||
		c1.PullRequest == nil || c1.PullRequest.URL != azureRepoURL+"/pullrequest/1" || len(c1.AcceptanceCriteria) != 2 || c1.AcceptanceCriteria[1].Text != "Docs mention retries" {
		t.Errorf("change = %+v", c1)
	}
	if c1.State != change.NeedsHuman {
		t.Errorf("state = %s: validation did not run", c1.State)
	}
	if _, err := h.db.ChangeByPullRequest(ctx, h.repo.ID, 2); err != nil {
		t.Errorf("a draft was not taken: %v", err)
	}
	if _, err := h.db.ChangeByPullRequest(ctx, h.repo.ID, 3); err == nil {
		t.Error("a fork's pull request became a change")
	}

	edited := h.gh.prs[1]
	edited.Title = "Add upload retries"
	h.gh.prs[1] = edited
	if err := h.s.Sync(ctx, h.repo); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.db.GetChange(ctx, c1.ID); got.Title != "Add upload retries" {
		t.Errorf("title after the edit = %q", got.Title)
	}

	abandoned := h.gh.prs[1]
	abandoned.State = "closed"
	h.gh.prs[1] = abandoned
	done := h.gh.prs[2]
	at := t0.Add(time.Hour)
	done.State, done.Merged, done.MergedAt, done.MergeCommitSHA, done.Commits = "closed", true, &at, "mc", 2
	done.MergedBy = &host.Actor{Login: "ben@example.com", Type: "User"}
	h.gh.prs[2] = done
	if err := h.s.Sync(ctx, h.repo); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.db.GetChange(ctx, c1.ID); got.State != change.Closed {
		t.Errorf("abandoned pull request: change is %s", got.State)
	}
	c2 := h.byPR(t, 2)
	if c2.State != change.Merged || len(h.eng.merges) != 1 || h.eng.merges[0].Commit != "mc" || h.eng.merges[0].MergedBy != "ben@example.com" || h.eng.merges[0].AutoMerge {
		t.Fatalf("completed pull request: change %s, merges %+v", c2.State, h.eng.merges)
	}
	// The change was waiting for a person when Azure DevOps completed the
	// pull request: the alert names the right host, and an unread policy
	// is not reported as an absent one.
	alerts, err := h.db.List(ctx, false)
	if err != nil || len(alerts) != 1 || alerts[0].Kind != alert.GateBypassed {
		t.Fatalf("alerts = %+v, %v", alerts, err)
	}
	if msg := alerts[0].Message; !strings.Contains(msg, "on Azure DevOps by ben@example.com") || strings.Contains(msg, "GitHub") || strings.Contains(msg, "required") {
		t.Errorf("alert = %s", msg)
	}
}

// TestPublisherSaysOnceWhatAHostCannotDoYet: until verdicts are published
// on Azure DevOps (WU-086) the publisher's calls answer ErrNotSupported;
// that is said once per repository, not as an error on every event.
func TestPublisherSaysOnceWhatAHostCannotDoYet(t *testing.T) {
	h := newHarnessOn(t, change.HostAzureDevOps, azureRepoURL)
	h.gh.createErr = fmt.Errorf("post a status on Azure DevOps: %w", host.ErrNotSupported)
	var logged bytes.Buffer
	p := &Publisher{Hosts: host.Registry{change.HostAzureDevOps: h.gh}, Store: h.db, Log: slog.New(slog.NewTextHandler(&logged, nil)), Now: func() time.Time { return t0 }}
	c, err := h.svc.Submit(ctx, change.ChangeInput{RepoID: h.repo.ID, SourceBranch: "feat", TargetBranch: "main", Title: "t", Intent: "i",
		AcceptanceCriteria: []change.Criterion{{Text: "Tests pass"}}, PullRequest: &change.PullRequestRef{Number: 1, URL: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	r := finishedRun()
	if err := h.db.CreateRun(ctx, run.Run{ID: r.ID, RepoID: h.repo.ID, ChangeID: c.ID, Branch: "feat", Iteration: 1, Status: run.Running, StartedAt: t0, Steps: []run.Step{}}); err != nil {
		t.Fatal(err)
	}
	if err := h.db.SetRunCommits(ctx, r.ID, "h1", "b1"); err != nil {
		t.Fatal(err)
	}
	step := events.Event{Type: events.StepStarted, RepoID: h.repo.ID, ChangeID: c.ID, RunID: r.ID}
	for i := 0; i < 3; i++ {
		if err := p.Handle(ctx, step); err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
	}
	if n := strings.Count(logged.String(), "not published"); n != 1 {
		t.Errorf("said %d times:\n%s", n, logged.String())
	}
}
