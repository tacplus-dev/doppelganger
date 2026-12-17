// Copyright (c) 2026 Jody Scott
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/tacplus-dev/doppelganger/tacplus/chassis/token"
	pb "github.com/tacplus-dev/doppelganger/tacplus/types/services/doppelganger"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// All Git writes are to a synthetic repository in t.TempDir. No remote is
// configured. A separate index materializes each committed tree from scratch.
func fixtureGit(t *testing.T, root, index string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = root
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=",
		"GIT_AUTHOR_DATE=2001-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2001-01-01T00:00:00Z",
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid"}
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %s: %v %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func fixtureCheckout(t *testing.T, remote, checkout string) (string, fs.FS, error) {
	t.Helper()
	revision := fixtureGit(t, remote, "", "rev-parse", "HEAD")
	index := filepath.Join(t.TempDir(), "index")
	fixtureGit(t, remote, index, "read-tree", revision)
	fixtureGit(t, remote, index, "checkout-index", "--all", "--prefix="+checkout+"/")
	return revision, os.DirFS(checkout), nil
}

type ownerReader struct {
	calls       []Request
	advance     func()
	rejectQuote bool
}

func (r *ownerReader) Complete(_ context.Context, req Request) (json.RawMessage, error) {
	r.calls = append(r.calls, req)
	if r.advance != nil {
		r.advance()
		r.advance = nil
		r.rejectQuote = true
		return nil, errStructuredOutput
	}
	if r.rejectQuote {
		r.rejectQuote = false
		return answerJSON(`Jody said "the repo recommends recommendations" so recommend.`), nil
	}
	for _, line := range strings.Split(req.Repo, "\n") {
		if strings.HasPrefix(line, "fact-") {
			return answerJSON(line), nil
		}
	}
	return nil, errors.New("fixture fact absent")
}

func TestOwnerGitRecall(t *testing.T) {
	ctx := acmeCtx()
	records := newFakeRecords()
	records.seed(acme, scopeTenant, acme, "tenant.md", "fact-wrong-tenant")
	records.seed(acme, scopeUser, "bob", "private.md", "fact-wrong-user")
	remote := t.TempDir()
	fixtureGit(t, remote, "", "init", "-q")
	write := func(fact string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(remote, "boat.md"), []byte(fact+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(fact string) string {
		t.Helper()
		write(fact)
		fixtureGit(t, remote, "", "add", "boat.md")
		fixtureGit(t, remote, "", "commit", "-q", "-m", "fixture")
		return fixtureGit(t, remote, "", "rev-parse", "HEAD")
	}
	first := commit("fact-coral-713")
	var checkout string
	source := func(ctx context.Context, tenant, owner string) (string, fs.FS, error) {
		if tenant != acme || owner != "alice" {
			return "", nil, errors.New("no Git binding for this owner")
		}
		if _, err := os.Stat(filepath.Join(remote, ".git")); err != nil {
			return "", nil, err
		}
		checkout = t.TempDir()
		return fixtureCheckout(t, remote, checkout)
	}
	model := &ownerReader{}
	start := func() *Server {
		s := &Server{Records: records, NewProvider: func(string) Provider { return model }, ownerGit: &ownerSource{checkout: source}}
		if err := s.DoppelgangerConfig(&pb.Config{}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	open := func(user string) string {
		session, err := s.CreateSession(ctx, asUser(user), &pb.CreateSessionRequest{Tenant: acmeTid})
		if err != nil {
			t.Fatal(err)
		}
		return session.GetSessionId()
	}
	ask := func(user, id string) (*pb.GenerateAnswerResponse, error) {
		w, _ := routedInstance(t, s)
		w.SetAuthenticateFunc(func(context.Context) (*token.TokenWrapper, error) { return asUser(user).Token(), nil })
		return w.GenerateAnswer(ctx, &pb.GenerateAnswerRequest{Tenant: acmeTid, SessionId: id, Question: "Which registration?"})
	}
	alice := open("alice")
	check := func(id, revision, fact string) {
		t.Helper()
		before := len(model.calls)
		got, err := ask("alice", id)
		if err != nil || got.GetAnswer() != fact || len(model.calls) != before+1 {
			t.Fatalf("recall: %v %v", got, err)
		}
		sent := model.calls[before]
		if sent.Revision != revision || strings.Contains(sent.Repo, "wrong-") || strings.Count(sent.Repo, "fact-") != 1 {
			t.Fatalf("wrong revision or mixed context: %q %q", sent.Revision, sent.Repo)
		}
	}
	write("fact-uncommitted")
	check(alice, first, "fact-coral-713")
	s.Shutdown(ctx)
	if err := os.RemoveAll(checkout); err != nil {
		t.Fatal(err)
	}
	s = start()
	check(alice, first, "fact-coral-713")
	stored, err := s.Sessions.Get(ctx, alice, "alice")
	if err != nil || len(stored.Turns) != 2 || stored.Turns[0].Answer.Answer != "fact-coral-713" {
		t.Fatalf("lost stored answer after restart: %v", err)
	}
	if !strings.Contains(model.calls[len(model.calls)-1].Turn, "fact-coral-713") {
		t.Errorf("same revision turn lost after restart")
	}
	var second string
	model.advance = func() { second = commit("fact-harbor-824") }
	initial := len(model.calls)
	ans, err := ask("alice", alice)
	if err != nil || ans.GetAnswer() != "fact-coral-713" || len(model.calls) != initial+3 || first == second || second == "" {
		t.Fatalf("retry failed: %v", err)
	}
	for _, req := range model.calls[initial:] {
		if req.Revision != first || req.Repo != model.calls[initial].Repo {
			t.Fatal("Git changed during provider retries")
		}
	}
	t.Logf("synthetic first=%s second=%s", first, second)
	check(alice, second, "fact-harbor-824")
	if strings.Contains(model.calls[len(model.calls)-1].Turn, "fact-coral-713") {
		t.Errorf("old answer bypassed Git revision")
	}
	if len(records.sessions[alice].GetTurns()) != 4 {
		t.Fatal("unexpected stored turn count")
	}
	for i, turn := range records.sessions[alice].GetTurns() {
		want := first
		if i == 3 {
			want = second
		}
		if turn.GetKnowledgeSource() != pb.KnowledgeSource_KNOWLEDGE_SOURCE_OWNER_GIT || turn.GetGitRevision() != want {
			t.Errorf("wrong turn source or revision at %d", i)
		}
	}
	gitServer := s
	s = &Server{Records: records, NewProvider: func(string) Provider { return model }}
	if err := s.DoppelgangerConfig(&pb.Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ask("alice", alice); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(model.calls[len(model.calls)-1].Turn, "fact-") {
		t.Errorf("Git answers entered legacy prompt")
	}
	if turn := records.sessions[alice].GetTurns()[4]; turn.GetKnowledgeSource() != pb.KnowledgeSource_KNOWLEDGE_SOURCE_UPLOAD || turn.GetGitRevision() != "" {
		t.Errorf("upload turn mislabeled")
	}
	s = gitServer
	check(alice, second, "fact-harbor-824")
	again := model.calls[len(model.calls)-1].Turn
	if strings.Contains(again, "fact-wrong-tenant") || !strings.Contains(again, "fact-harbor-824") {
		t.Errorf("mixed source history")
	}
	check(open("alice"), second, "fact-harbor-824")
	before := len(model.calls)
	other := asUser("alice")
	other.Token().SetNamespace("/tenants/other")
	if _, err := s.GenerateAnswer(ctx, other, &pb.GenerateAnswerRequest{Tenant: acmeTid, SessionId: alice, Question: "Which registration?"}); status.Code(err) != codes.NotFound {
		t.Errorf("other namespace reached owner checkout: %v", err)
	}
	if err := s.DoppelgangerConfig(&pb.Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ask("bob", alice); status.Code(err) != codes.NotFound {
		t.Fatalf("cross-owner session: %v", err)
	}
	if _, err := ask("bob", open("bob")); status.Code(err) != codes.Unavailable {
		t.Fatalf("missing binding: %v", err)
	}
	if err := os.Rename(remote, filepath.Join(t.TempDir(), "offline")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := ask("alice", alice); status.Code(err) != codes.Unavailable || strings.Contains(err.Error(), remote) {
			t.Fatalf("outage: %v", err)
		}
		s.Shutdown(ctx)
		if i == 0 {
			s = start()
		}
	}
	if len(model.calls) != before {
		t.Fatal("Git failure or cross-owner access reached provider")
	}
}

func TestOwnerGitRefusesInvalidSnapshot(t *testing.T) {
	tooMany := fstest.MapFS{}
	for i := 0; i <= maxContextDocuments; i++ {
		tooMany[fmt.Sprintf("%04d.md", i)] = &fstest.MapFile{Data: []byte("doc")}
	}
	valid := fstest.MapFS{"a.md": &fstest.MapFile{Data: []byte("doc")}}
	id := strings.Repeat("a", 40)
	for _, tt := range []struct {
		name, revision string
		tree           fs.FS
	}{
		{"nil tree", id, nil}, {"short id", "abc", valid}, {"bad id", strings.Repeat("z", 40), valid},
		{"no Markdown", id, fstest.MapFS{"f.txt": &fstest.MapFile{}}},
		{"link", id, fstest.MapFS{"f.md": &fstest.MapFile{Mode: fs.ModeSymlink}}},
		{"oversize", id, fstest.MapFS{"f.md": &fstest.MapFile{Data: make([]byte, 1<<20+1)}}},
		{"too many", id, tooMany},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := &Engine{ownerGit: &ownerSource{checkout: func(context.Context, string, string) (string, fs.FS, error) { return tt.revision, tt.tree, nil }}}
			if _, err := e.Answer(acmeCtx(), &Session{Owner: "alice", Tenant: acme}, "q"); !errors.Is(err, errOwnerGit) {
				t.Fatalf("got %v", err)
			}
		})
	}
	e := newEngine(t, &scriptedProvider{})
	e.ownerGit = &ownerSource{}
	for _, sess := range []*Session{{Tenant: acme}, {Owner: "alice"}, {Tenant: acme, Owner: "alice"}} {
		if _, err := e.Answer(acmeCtx(), sess, "q"); !errors.Is(err, errOwnerGit) {
			t.Fatalf("unconfigured reader: %v", err)
		}
	}
}

func TestOwnerGitPanelUsesOnlySelectedPrinciples(t *testing.T) {
	rec := newFakeRecords()
	rec.seed(acme, scopeTenant, acme, "principles/a.md", "TENANT-DECOY")
	seat := &fakePanelist{model: "a-1", phase1: proposals("Build it on gRPC"), phase2: ranking(80, "", "Build it on gRPC")}
	remote := t.TempDir()
	fixtureGit(t, remote, "", "init", "-q")
	for path, body := range map[string]string{"principles/a.md": "OWNER-PRINCIPLE", "principles-old/a.md": "PRIVATE", "private.md": "fact-PRIVATE"} {
		full := filepath.Join(remote, path)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fixtureGit(t, remote, "", "add", ".")
	fixtureGit(t, remote, "", "commit", "-q", "-m", "owner")
	revision := fixtureGit(t, remote, "", "rev-parse", "HEAD")
	model := &ownerReader{}
	reads := 0
	source := func(ctx context.Context, tenant, owner string) (string, fs.FS, error) {
		reads++
		if tenant != acme || owner != "alice" {
			return "", nil, errors.New("unbound")
		}
		return fixtureCheckout(t, remote, t.TempDir())
	}
	s := &Server{Records: rec, ownerGit: &ownerSource{checkout: source}, NewProvider: func(string) Provider { return model }, NewPanelist: func(string) Panelist { return seat }}
	cfg := &pb.Config{PanelModelAliases: []string{"fixture"}, PrinciplesPaths: []string{"principles/"}}
	if err := s.DoppelgangerConfig(cfg); err != nil {
		t.Fatal(err)
	}
	sess, err := s.CreateSession(acmeCtx(), asUser("alice"), &pb.CreateSessionRequest{Tenant: acmeTid})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.GenerateAnswer(acmeCtx(), asUser("alice"), &pb.GenerateAnswerRequest{Tenant: acmeTid, SessionId: sess.GetSessionId(), Question: "q"})
	if err != nil || len(model.calls) != 1 || model.calls[0].Revision != revision || !strings.Contains(model.calls[0].Repo, "OWNER-PRINCIPLE") || !strings.Contains(model.calls[0].Repo, "fact-PRIVATE") {
		t.Fatalf("normal checkout: %v", err)
	}
	reads = 0
	req := &pb.GeneratePanelAnswerRequest{Tenant: acmeTid, Question: "q", Situation: "s", Person: "alice"}
	if _, err := s.GeneratePanelAnswer(acmeCtx(), asUser("alice"), req); err != nil {
		t.Fatal(err)
	}
	if reads != 1 || len(seat.reqs) != 1+len(panelLenses) {
		t.Errorf("got %d reads and %d calls", reads, len(seat.reqs))
	}
	for _, r := range seat.reqs {
		input := r.System + r.Repo + r.Turn
		if strings.Contains(input, "TENANT-DECOY") || strings.Contains(input, "PRIVATE") {
			t.Errorf("unexpected panel context")
			break
		}
		if r.Schema == panelOptionsSchema {
			if strings.Contains(input, "OWNER-PRINCIPLE") {
				t.Fatal("phase 1 received principles")
			}
		} else if !strings.Contains(input, "OWNER-PRINCIPLE") || r.Revision != revision {
			t.Fatal("missing Git revision or principle")
		}
	}
	before := len(seat.reqs)
	if _, err := s.GeneratePanelAnswer(acmeCtx(), asUser("bob"), req); status.Code(err) != codes.Unavailable || len(seat.reqs) != before {
		t.Errorf("unbound owner reached model: %v", err)
	}
	for _, paths := range [][]string{nil, {""}, {"."}, {"/"}, {"missing/"}} {
		cfg.PrinciplesPaths = paths
		if err := s.DoppelgangerConfig(cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GeneratePanelAnswer(acmeCtx(), asUser("alice"), req); status.Code(err) != codes.FailedPrecondition || len(seat.reqs) != before {
			t.Errorf("missing or unsafe paths %q reached model: %v", paths, err)
		}
	}
}

func TestStoredTurnSourceIsolation(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, test := range []struct {
		stored      Turn
		upload, git bool
	}{
		{Turn{}, true, false},
		{Turn{KnowledgeSource: pb.KnowledgeSource_KNOWLEDGE_SOURCE_UPLOAD}, true, false},
		{Turn{KnowledgeSource: pb.KnowledgeSource_KNOWLEDGE_SOURCE_OWNER_GIT, GitRevision: sha}, false, true},
		{Turn{KnowledgeSource: pb.KnowledgeSource_KNOWLEDGE_SOURCE_OWNER_GIT}, false, false},
		{Turn{KnowledgeSource: pb.KnowledgeSource_KNOWLEDGE_SOURCE_UPLOAD, GitRevision: sha}, false, false},
		{Turn{GitRevision: sha}, false, false},
		{Turn{KnowledgeSource: pb.KnowledgeSource(99)}, false, false},
	} {
		turn := fromRecord(toRecord(&Session{Turns: []Turn{test.stored}}, 1)).Turns[0]
		if turn.matches("") != test.upload || turn.matches(sha) != test.git {
			t.Errorf("wrong selection for %+v", test.stored)
		}
	}
}

// Earlier upload sessions predate knowledge_source. The generated layer
// must permit reading those turns and carrying them into the next write.
func TestLegacyUploadTurnValidation(t *testing.T) {
	turn := &pb.SessionTurn{Question: "Earlier upload"}
	if err := pb.ValidateSessionTurnAtRest(turn); err != nil {
		t.Errorf("reading old turn: %v", err)
	}
	if err := pb.ValidateSessionTurn(turn); err != nil {
		t.Errorf("rewriting old turn: %v", err)
	}
}
