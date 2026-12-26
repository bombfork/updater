package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// api is a fake GitHub API: canned JSON answers per "METHOD /path", and a
// record of the request bodies received.
type api struct {
	t      *testing.T
	mux    *http.ServeMux
	bodies map[string][]string
}

func newAPI(t *testing.T) (*api, *Repo) {
	t.Helper()
	a := &api{t: t, mux: http.NewServeMux(), bodies: map[string][]string{}}
	server := httptest.NewServer(a.mux)
	t.Cleanup(server.Close)
	repo, err := newRepoAt("acme", "app", server.Client(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return a, repo
}

// on answers pattern ("METHOD /repos/acme/app/...") with status and body.
func (a *api) on(pattern string, status int, body string) {
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		received, err := io.ReadAll(r.Body)
		if err != nil {
			a.t.Error(err)
		}
		a.bodies[pattern] = append(a.bodies[pattern], string(received))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			a.t.Error(err)
		}
	})
}

// sent decodes the only request body received for pattern.
func (a *api) sent(pattern string) map[string]any {
	a.t.Helper()
	bodies := a.bodies[pattern]
	if len(bodies) != 1 {
		a.t.Fatalf("%s: got %d requests, want 1", pattern, len(bodies))
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(bodies[0]), &decoded); err != nil {
		a.t.Fatalf("%s: body %q: %v", pattern, bodies[0], err)
	}
	return decoded
}

const notFound = `{"message":"Not Found"}`

func TestDefaultBranch(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app", 200, `{"default_branch":"trunk"}`)

	got, err := repo.DefaultBranch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "trunk" {
		t.Errorf("DefaultBranch() = %q, want %q", got, "trunk")
	}
}

func TestBranch(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/git/ref/heads/updater/go/compatible", 200, `{"object":{"sha":"c1"}}`)
	a.on("GET /repos/acme/app/git/commits/c1", 200, `{"sha":"c1","tree":{"sha":"t1"},"parents":[{"sha":"p1"}]}`)

	got, err := repo.Branch(context.Background(), "updater/go/compatible")
	if err != nil {
		t.Fatal(err)
	}
	want := &Branch{SHA: "c1", TreeSHA: "t1", Parents: []string{"p1"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Branch() = %+v, want %+v", got, want)
	}
}

func TestBranchNotFound(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/git/ref/heads/missing", 404, notFound)

	if _, err := repo.Branch(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestAhead(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/compare/{basehead...}", 200, `{"commits":[
		{"sha":"c1","author":{"login":"updater[bot]"},"committer":{"login":"web-flow"},"parents":[{"sha":"p0"}]},
		{"sha":"c2","author":{"login":"ada"},"committer":{"login":"ada"},"parents":[{"sha":"c1"}]},
		{"sha":"c3","commit":{"committer":{"name":"Unknown","email":"nobody@example.com"}}},
		{"sha":"m1","author":{"login":"ada"},"committer":{"login":"web-flow"},"parents":[{"sha":"c3"},{"sha":"p1"}]}
	],"files":[
		{"filename":"go.mod","sha":"b1","status":"modified"},
		{"filename":"new.go","sha":"b2","status":"added"},
		{"filename":"vendor/old.go","sha":"b3","status":"removed"},
		{"filename":"b.go","previous_filename":"a.go","sha":"b4","status":"renamed"}
	]}`)

	got, err := repo.Ahead(context.Background(), "main", "updater/go/compatible")
	if err != nil {
		t.Fatal(err)
	}
	want := &Ahead{
		Commits: []Commit{
			{SHA: "c1", Author: "updater[bot]", Committer: WebFlow},
			{SHA: "c2", Author: "ada", Committer: "ada"},
			// A commit GitHub matches to no account has no login.
			{SHA: "c3"},
			{SHA: "m1", Author: "ada", Committer: WebFlow, Merge: true},
		},
		Files: []ChangedFile{
			{Path: "go.mod", SHA: "b1"},
			{Path: "new.go", SHA: "b2"},
			{Path: "vendor/old.go", SHA: "b3", Removed: true},
			{Path: "b.go", SHA: "b4"},
			{Path: "a.go", Removed: true},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Ahead() = %+v, want %+v", got, want)
	}
}

func TestBlobSHA(t *testing.T) {
	// As `git hash-object` names them.
	for content, want := range map[string]string{
		"":        "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391",
		"hello\n": "ce013625030ba8dba906f756967f9e9ca394464a",
	} {
		if got := BlobSHA([]byte(content)); got != want {
			t.Errorf("BlobSHA(%q) = %s, want %s", content, got, want)
		}
	}
}

func TestCreateTree(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/git/commits/p1", 200, `{"sha":"p1","tree":{"sha":"base"}}`)
	a.on("POST /repos/acme/app/git/blobs", 201, `{"sha":"blob1"}`)
	a.on("POST /repos/acme/app/git/trees", 201, `{"sha":"t2"}`)

	got, err := repo.CreateTree(context.Background(), "p1", []FileChange{
		{Path: "go.mod", Content: []byte("module x\n")},
		{Path: "scripts/run.sh", Content: []byte("#!/bin/sh\n"), Executable: true},
		{Path: "vendor/old.go", Delete: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "t2" {
		t.Errorf("CreateTree() = %q, want %q", got, "t2")
	}

	if n := len(a.bodies["POST /repos/acme/app/git/blobs"]); n != 2 {
		t.Errorf("created %d blobs, want 2", n)
	}
	tree := a.sent("POST /repos/acme/app/git/trees")
	if tree["base_tree"] != "base" {
		t.Errorf("base_tree = %v, want %q", tree["base_tree"], "base")
	}
	want := []any{
		map[string]any{"path": "go.mod", "mode": "100644", "type": "blob", "sha": "blob1"},
		map[string]any{"path": "scripts/run.sh", "mode": "100755", "type": "blob", "sha": "blob1"},
		// A null SHA is what deletes the path.
		map[string]any{"path": "vendor/old.go", "mode": "100644", "type": "blob", "sha": nil},
	}
	if !reflect.DeepEqual(tree["tree"], want) {
		t.Errorf("tree entries = %v, want %v", tree["tree"], want)
	}
}

func TestCreateTreeWithoutFiles(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/git/commits/p1", 200, `{"sha":"p1","tree":{"sha":"base"}}`)

	got, err := repo.CreateTree(context.Background(), "p1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "base" {
		t.Errorf("CreateTree() = %q, want the parent tree %q", got, "base")
	}
}

func TestCreateCommitLeavesIdentityToGitHub(t *testing.T) {
	a, repo := newAPI(t)
	a.on("POST /repos/acme/app/git/commits", 201, `{"sha":"c9"}`)

	got, err := repo.CreateCommit(context.Background(), "p1", "t2", "deps(go): bump go deps\n")
	if err != nil {
		t.Fatal(err)
	}
	if got != "c9" {
		t.Errorf("CreateCommit() = %q, want %q", got, "c9")
	}
	sent := a.sent("POST /repos/acme/app/git/commits")
	want := map[string]any{
		"message": "deps(go): bump go deps\n",
		"tree":    "t2",
		"parents": []any{"p1"},
	}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("commit payload = %v, want %v", sent, want)
	}
}

func TestSetBranchCreates(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/git/ref/heads/updater/go/compatible", 404, notFound)
	a.on("POST /repos/acme/app/git/refs", 201, `{}`)

	if err := repo.SetBranch(context.Background(), "updater/go/compatible", "c9"); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"ref": "refs/heads/updater/go/compatible", "sha": "c9"}
	if sent := a.sent("POST /repos/acme/app/git/refs"); !reflect.DeepEqual(sent, want) {
		t.Errorf("payload = %v, want %v", sent, want)
	}
}

func TestSetBranchForcesExisting(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/git/ref/heads/updater/go/compatible", 200, `{"object":{"sha":"old"}}`)
	a.on("PATCH /repos/acme/app/git/refs/heads/updater/go/compatible", 200, `{}`)

	if err := repo.SetBranch(context.Background(), "updater/go/compatible", "c9"); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"sha": "c9", "force": true}
	if sent := a.sent("PATCH /repos/acme/app/git/refs/heads/updater/go/compatible"); !reflect.DeepEqual(sent, want) {
		t.Errorf("payload = %v, want %v", sent, want)
	}
}

func TestDeleteBranchAlreadyGone(t *testing.T) {
	a, repo := newAPI(t)
	a.on("DELETE /repos/acme/app/git/refs/heads/gone", 422, `{"message":"Reference does not exist"}`)

	if err := repo.DeleteBranch(context.Background(), "gone"); err != nil {
		t.Errorf("DeleteBranch() = %v, want nil", err)
	}
}

func TestOpenPullRequest(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/pulls", 200, `[{"number":7,"title":"t","body":"b","html_url":"https://example.com/7","user":{"login":"updater[bot]"}}]`)

	got, err := repo.OpenPullRequest(context.Background(), "updater/go/compatible")
	if err != nil {
		t.Fatal(err)
	}
	want := &PullRequest{Author: "updater[bot]", Number: 7, Title: "t", Body: "b", URL: "https://example.com/7"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OpenPullRequest() = %+v, want %+v", got, want)
	}
}

func TestOpenPullRequestNotFound(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/pulls", 200, `[]`)

	if _, err := repo.OpenPullRequest(context.Background(), "updater/go/compatible"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestPullRequestWrites(t *testing.T) {
	a, repo := newAPI(t)
	a.on("POST /repos/acme/app/pulls", 201, `{"number":8,"html_url":"https://example.com/8"}`)
	a.on("PATCH /repos/acme/app/pulls/8", 200, `{}`)
	a.on("POST /repos/acme/app/issues/8/comments", 201, `{}`)
	ctx := context.Background()

	pr, err := repo.CreatePullRequest(ctx, "updater/go/compatible", "main", "title", "body")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 8 {
		t.Errorf("created #%d, want #8", pr.Number)
	}
	want := map[string]any{"title": "title", "body": "body", "head": "updater/go/compatible", "base": "main"}
	if sent := a.sent("POST /repos/acme/app/pulls"); !reflect.DeepEqual(sent, want) {
		t.Errorf("create payload = %v, want %v", sent, want)
	}

	if err := repo.ClosePullRequest(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if sent := a.sent("PATCH /repos/acme/app/pulls/8"); !reflect.DeepEqual(sent, map[string]any{"state": "closed"}) {
		t.Errorf("close payload = %v", sent)
	}

	if err := repo.Comment(ctx, 8, "hello"); err != nil {
		t.Fatal(err)
	}
	if sent := a.sent("POST /repos/acme/app/issues/8/comments"); !reflect.DeepEqual(sent, map[string]any{"body": "hello"}) {
		t.Errorf("comment payload = %v", sent)
	}
}

func TestComments(t *testing.T) {
	a, repo := newAPI(t)
	a.on("GET /repos/acme/app/issues/8/comments", 200, `[{"body":"one"},{"body":"two"}]`)

	got, err := repo.Comments(context.Background(), 8)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "one,two" {
		t.Errorf("Comments() = %q", got)
	}
}

func TestAssign(t *testing.T) {
	a, repo := newAPI(t)
	// GitHub answers 201 and leaves out who cannot be assigned.
	a.on("POST /repos/acme/app/issues/8/assignees", 201, `{"number":8,"assignees":[{"login":"Ada"}]}`)

	refused, err := repo.Assign(context.Background(), 8, []string{"ada", "grace"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"grace"}; !reflect.DeepEqual(refused, want) {
		t.Errorf("refused = %q, want %q", refused, want)
	}
	want := map[string]any{"assignees": []any{"ada", "grace"}}
	if sent := a.sent("POST /repos/acme/app/issues/8/assignees"); !reflect.DeepEqual(sent, want) {
		t.Errorf("payload = %v, want %v", sent, want)
	}
}

func TestAssignFails(t *testing.T) {
	a, repo := newAPI(t)
	a.on("POST /repos/acme/app/issues/8/assignees", 403, `{"message":"Resource not accessible by integration"}`)

	if _, err := repo.Assign(context.Background(), 8, []string{"ada"}); err == nil || !strings.Contains(err.Error(), "assign pull request #8") {
		t.Errorf("err = %v, want it to name the pull request", err)
	}
}
