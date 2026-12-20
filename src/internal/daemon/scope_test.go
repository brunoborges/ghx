package daemon

import (
	"context"
	"strings"
	"testing"

	"github.com/brunoborges/ghx/src/internal/authenv"
	execctx "github.com/brunoborges/ghx/src/internal/context"
	"github.com/brunoborges/ghx/src/internal/executor"
	"github.com/brunoborges/ghx/src/internal/protocol"
)

// countingHandler returns a handler whose gh always succeeds, echoing its
// arguments, and a pointer to how many times it ran.
func countingHandler() (*Handler, *int) {
	h := newTestHandler()
	calls := 0
	h.execute = func(_ context.Context, _ string, args []string, _ string, _ authenv.Environment) *executor.Result {
		calls++
		return &executor.Result{Stdout: []byte(strings.Join(args, " "))}
	}
	return h, &calls
}

func execFrom(h *Handler, repo string, args ...string) *protocol.Response {
	return h.Handle(&protocol.Request{
		Type:    protocol.TypeExec,
		Args:    args,
		Context: execctx.ExecContext{Host: "github.com", Repo: repo, Branch: "main", TokenHash: "one"},
	})
}

// Owner-scoped reads name what they read in argv, so the checkout they happen
// to run in must not split the entry. A project board is the expensive case:
// one entry per checkout is one GraphQL spend per checkout.
func TestHandlerOwnerScopedReadsShareAcrossCheckouts(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"project item-list", []string{"project", "item-list", "11", "--owner", "owner", "--format", "json"}},
		{"project field-list", []string{"project", "field-list", "11", "--owner", "owner", "--format", "json"}},
		{"project view", []string{"project", "view", "11", "--owner", "owner"}},
		{"project list", []string{"project", "list", "--owner", "owner"}},
		{"project list current user", []string{"project", "list"}},
		{"gist list", []string{"gist", "list"}},
		{"search issues", []string{"search", "issues", "is:open"}},
		{"org list", []string{"org", "list"}},
		{"repo list", []string{"repo", "list"}},
		{"owner-level api read", []string{"api", "users/owner/projectsV2/11/items"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, calls := countingHandler()
			if got := execFrom(h, "owner/a", tt.args...); got.Cached {
				t.Fatal("first read served from cache")
			}
			if got := execFrom(h, "owner/b", tt.args...); !got.Cached {
				t.Fatalf("read from another checkout missed the cache: %+v", got)
			}
			if *calls != 1 || h.cache.Size() != 1 {
				t.Fatalf("executions = %d, entries = %d, want 1 and 1", *calls, h.cache.Size())
			}
			if entry := h.cache.Get(h.cache.Keys()[0]); entry.Repo != "" {
				t.Fatalf("entry recorded under repo %q, want the shared namespace", entry.Repo)
			}
		})
	}
}

// Sharing is by what the command names, not by dropping identity: another
// owner, another board, another account, or another host is another entry.
func TestHandlerProjectReadsDoNotCollide(t *testing.T) {
	board := []string{"project", "item-list", "11", "--owner", "owner"}
	tests := []struct {
		name string
		args []string
		ctx  execctx.ExecContext
	}{
		{"other owner", []string{"project", "item-list", "11", "--owner", "other"},
			execctx.ExecContext{Host: "github.com", Repo: "owner/b", TokenHash: "one"}},
		{"other number", []string{"project", "item-list", "12", "--owner", "owner"},
			execctx.ExecContext{Host: "github.com", Repo: "owner/b", TokenHash: "one"}},
		{"other account", board,
			execctx.ExecContext{Host: "github.com", Repo: "owner/b", TokenHash: "two"}},
		{"other host", board,
			execctx.ExecContext{Host: "ghe.io", Repo: "owner/b", TokenHash: "one"}},
		{"current user is not a named owner", []string{"project", "item-list", "11"},
			execctx.ExecContext{Host: "github.com", Repo: "owner/b", TokenHash: "one"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, calls := countingHandler()
			execFrom(h, "owner/a", board...)
			got := h.Handle(&protocol.Request{Type: protocol.TypeExec, Args: tt.args, Context: tt.ctx})
			if got.Cached || *calls != 2 {
				t.Fatalf("cached = %v, executions = %d, want a fresh read", got.Cached, *calls)
			}
		})
	}
}

// The mutation that changes a board is run from some particular checkout, so
// it has to reach the shared entry other checkouts are reading.
func TestHandlerProjectMutationFlushesBoardCachedElsewhere(t *testing.T) {
	tests := []struct {
		name     string
		mutation []string
	}{
		{"item-edit", []string{"project", "item-edit", "--id", "PVTI_1", "--project-id", "PVT_1", "--field-id", "F", "--single-select-option-id", "O"}},
		{"item-add", []string{"project", "item-add", "11", "--owner", "owner", "--url", "https://github.com/owner/a/issues/1"}},
		{"item-delete", []string{"project", "item-delete", "11", "--owner", "owner", "--id", "PVTI_1"}},
		{"field-create", []string{"project", "field-create", "11", "--owner", "owner", "--name", "Risk", "--data-type", "NUMBER"}},
		// link names a repository in argv; the board it changes is still shared.
		{"link", []string{"project", "link", "11", "--owner", "owner", "--repo", "owner/a"}},
		// Agents also mutate Projects v2 over raw GraphQL, which classifies as
		// an API write.
		{"graphql mutation", []string{"api", "graphql", "-f", "query=mutation { updateProjectV2ItemFieldValue(input: {}) { clientMutationId } }"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := countingHandler()
			board := []string{"project", "item-list", "11", "--owner", "owner", "--format", "json"}
			execFrom(h, "owner/b", board...)
			if !execFrom(h, "owner/b", board...).Cached {
				t.Fatal("board read did not warm the cache")
			}
			execFrom(h, "owner/a", tt.mutation...)
			if execFrom(h, "owner/b", board...).Cached {
				t.Fatal("stale board survived a project mutation from another checkout")
			}
		})
	}
}

// The same stored-repo mismatch affected the reads that were already
// repo-independent: keyed without a repo, recorded under the first caller's.
func TestHandlerSharedEntriesAreInvalidatedFromAnyCheckout(t *testing.T) {
	tests := []struct {
		name     string
		read     []string
		mutation []string
	}{
		{"gist", []string{"gist", "list"}, []string{"gist", "edit", "abc123"}},
		{"repo list", []string{"repo", "list"}, []string{"repo", "create", "owner/new", "--private"}},
		{"owner-level api read", []string{"api", "user"}, []string{"pr", "merge", "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := countingHandler()
			execFrom(h, "owner/b", tt.read...)
			execFrom(h, "owner/a", tt.mutation...)
			if execFrom(h, "owner/b", tt.read...).Cached {
				t.Fatalf("%q survived %q from another checkout", tt.read, tt.mutation)
			}
		})
	}
}

// Repository-scoped commands keep their old behaviour exactly, including an
// explicit -R target: sharing owner-level reads must not leak one
// repository's answers into another, or flush them.
func TestHandlerRepoScopedReadsStayPerRepository(t *testing.T) {
	h, _ := countingHandler()
	execFrom(h, "owner/a", "pr", "list")
	if execFrom(h, "owner/b", "pr", "list").Cached {
		t.Fatal("pr list for owner/b served owner/a's entry")
	}
	execFrom(h, "owner/a", "pr", "merge", "1")
	if execFrom(h, "owner/a", "pr", "list").Cached {
		t.Fatal("pr list survived a merge in its own repository")
	}
	if !execFrom(h, "owner/b", "pr", "list").Cached {
		t.Fatal("a merge in owner/a flushed owner/b's pr list")
	}

	execFrom(h, "owner/a", "pr", "list", "-R", "owner/target")
	if !execFrom(h, "owner/b", "pr", "list", "-R", "owner/target").Cached {
		t.Fatal("explicit -R read not shared across checkouts")
	}
	execFrom(h, "owner/b", "pr", "merge", "2")
	if !execFrom(h, "owner/a", "pr", "list", "-R", "owner/target").Cached {
		t.Fatal("a merge in owner/b flushed owner/target's pr list")
	}
	execFrom(h, "owner/b", "pr", "merge", "2", "-R", "owner/target")
	if execFrom(h, "owner/a", "pr", "list", "-R", "owner/target").Cached {
		t.Fatal("explicit -R read survived a merge targeting it")
	}
}

// Closing an issue or merging a pull request changes what item-list returns
// without any project command running.
func TestHandlerIssueAndPRMutationsFlushProjectBoards(t *testing.T) {
	tests := []struct {
		name     string
		mutation []string
		flushes  bool
	}{
		{"pr merge", []string{"pr", "merge", "1"}, true},
		{"pr create", []string{"pr", "create", "--title", "x"}, true},
		{"issue close", []string{"issue", "close", "1"}, true},
		{"issue edit", []string{"issue", "edit", "1", "--title", "y"}, true},
		{"run cancel", []string{"run", "cancel", "7"}, false},
		{"release create", []string{"release", "create", "v1"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := countingHandler()
			board := []string{"project", "item-list", "11", "--owner", "owner", "--format", "json"}
			execFrom(h, "owner/b", board...)
			execFrom(h, "owner/a", tt.mutation...)
			if cached := execFrom(h, "owner/b", board...).Cached; cached == tt.flushes {
				t.Fatalf("board cached = %v after %q, want flushed = %v", cached, tt.mutation, tt.flushes)
			}
		})
	}
}
