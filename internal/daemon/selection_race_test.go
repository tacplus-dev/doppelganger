// Copyright (c) 2026 Jody Scott
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/tacplus-dev/doppelganger/tacplus/chassis/servicemanager"
	"github.com/tacplus-dev/doppelganger/tacplus/types/sys/grpcconfig"
	q "github.com/tacplus-dev/doppelganger/tacplus/types/vservices/query"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func selectionOwner(t *testing.T) (context.Context, *servicemanager.Caller, gitSettings, *selectionFixture) {
	ctx := withTargetTenant(t.Context(), "00000001")
	c := asUser("spiffe://example.invalid/users/coralabc")
	c.Token().SetNamespace("/tenants/people")
	records := &selectionFixture{rows: map[string]*q.GetGitSelectionResponse{}}
	settings := gitSettings{&grpcconfig.Config{SpiffeTrustDomain: "example.invalid"}, records}
	if err := settings.update(ctx, c, "coral", 0); err != nil {
		t.Fatal(err)
	}
	return ctx, c, settings, records
}

// delayedFile parks the load at its first Open of name until proceed closes.
type delayedFile struct {
	fs.FS
	name    string
	once    *sync.Once
	started chan struct{}
	proceed chan struct{}
}

func (d delayedFile) Open(name string) (fs.File, error) {
	if name == d.name {
		d.once.Do(func() {
			close(d.started)
			<-d.proceed
		})
	}
	return d.FS.Open(name)
}

func TestRevokeWhileLoading(t *testing.T) {
	principles := []string{"principles"}
	for _, tc := range []struct {
		name, change, park string
		paths              []string
		want               error
	}{
		{"revoke", "revoke", "fact.md", nil, errOwnerGit},
		{"same-reference", "reselect", "fact.md", nil, errOwnerGit},
		{"replace", "replace", "fact.md", nil, errOwnerGit},
		{"lost-row", "lose", "fact.md", nil, errOwnerGit},
		{"unchanged", "", "fact.md", nil, nil},
		{"panel-revoke", "revoke", "principles/rule.md", principles, errOwnerGit},
		{"panel-unchanged", "", "principles/rule.md", principles, nil},
		// The walk starts by opening the root. Nothing matches these paths.
		{"no-principles-revoke", "revoke", ".", []string{"absent"}, errOwnerGit},
		{"no-principles-unchanged", "", ".", []string{"absent"}, errNoPrinciples},
		// The resolver withdraws its own grant while the selection stays.
		// principles/rule.md is the last file the walk reads.
		{"grant-withdrawn", "ungrant", "principles/rule.md", nil, errOwnerGit},
		{"panel-grant-withdrawn", "ungrant", "principles/rule.md", principles, errOwnerGit},
		{"no-principles-grant-withdrawn", "ungrant", ".", []string{"absent"}, errOwnerGit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, c, s, records := selectionOwner(t)
			tree := fstest.MapFS{"fact.md": {Data: []byte("pending")}, "principles/rule.md": {Data: []byte("pending")}}
			d := delayedFile{tree, tc.park, &sync.Once{}, make(chan struct{}), make(chan struct{})}
			var granted atomic.Bool
			granted.Store(true)
			source := s.source(func(context.Context, string, string) (gitCheckout, error) {
				return gitCheckout{strings.Repeat("a", 40), d, func(context.Context) bool { return granted.Load() }}, nil
			})
			type result struct {
				body, revision string
				err            error
			}
			done := make(chan result, 1)
			go func() {
				body, rev, err := source.load(ctx, c.Token().GetNamespace(), c.Token().GetPrincipal(), tc.paths)
				done <- result{body, rev, err}
			}()
			select {
			case <-d.started:
			case <-done:
				t.Fatal("did not read checkout")
			}
			switch tc.change {
			case "revoke", "reselect":
				if err := s.update(ctx, c, "", 1); err != nil {
					t.Error(err)
				}
				if tc.change == "reselect" {
					if err := s.update(ctx, c, "coral", 2); err != nil {
						t.Error(err)
					}
				}
			case "replace":
				if err := s.update(ctx, c, "other", 1); err != nil {
					t.Error(err)
				}
			case "lose":
				delete(records.rows, "coralabc")
			case "ungrant":
				granted.Store(false)
			}
			close(d.proceed)
			r := <-done
			if r.err != tc.want || (r.body != "") != (tc.want == nil) || (r.revision != "") != (tc.want == nil) {
				t.Fatalf("load after %q: error %v, %d bytes, revision %q", tc.change, r.err, len(r.body), r.revision)
			}
		})
	}
}

// A layer that hides the selection recheck must stop every load.
func TestSelectionRecheckRequired(t *testing.T) {
	ctx, c, s, _ := selectionOwner(t)
	source := s.source(func(context.Context, string, string) (gitCheckout, error) {
		return gitCheckout{strings.Repeat("a", 40), fstest.MapFS{"fact.md": {Data: []byte("live")}}, func(context.Context) bool { return true }}, nil
	})
	load := func() (string, error) {
		body, _, err := source.load(ctx, c.Token().GetNamespace(), c.Token().GetPrincipal(), nil)
		return body, err
	}
	if body, err := load(); err != nil || body == "" {
		t.Fatal("selected checkout unavailable")
	}
	checkout := source.checkout
	source.checkout = func(ctx context.Context, ns, owner string) (string, fs.FS, error) {
		revision, tree, err := checkout(ctx, ns, owner)
		return revision, struct{ fs.FS }{tree}, err
	}
	if body, err := load(); err != errOwnerGit || body != "" {
		t.Fatal("checkout accepted without its selection recheck")
	}
}

// A resolver that gives no grant check, or no tree, is refused before any read.
func TestResolverGrantRequired(t *testing.T) {
	ctx, c, s, _ := selectionOwner(t)
	var opens atomic.Int32
	tree := countedOpens{fstest.MapFS{"fact.md": {Data: []byte("live")}}, &opens}
	for name, checkout := range map[string]gitCheckout{
		"no-grant": {strings.Repeat("a", 40), tree, nil},
		"no-tree":  {strings.Repeat("a", 40), nil, func(context.Context) bool { return true }},
	} {
		t.Run(name, func(t *testing.T) {
			source := s.source(func(context.Context, string, string) (gitCheckout, error) { return checkout, nil })
			if body, _, err := source.load(ctx, c.Token().GetNamespace(), c.Token().GetPrincipal(), nil); err != errOwnerGit || body != "" || opens.Load() != 0 {
				t.Fatalf("incomplete resolver result accepted: %v, %d opens", err, opens.Load())
			}
		})
	}
}

type countedOpens struct {
	fs.FS
	opens *atomic.Int32
}

func (c countedOpens) Open(name string) (fs.File, error) {
	c.opens.Add(1)
	return c.FS.Open(name)
}

// uncertainSelection replaces the outcome of the next write.
type uncertainSelection struct {
	*selectionFixture
	mode   string
	writes int
}

func (f *uncertainSelection) outcome(rev int64, commit func() (*q.RecordWriteResult, error)) (*q.RecordWriteResult, error) {
	f.writes++
	switch f.mode {
	case "before":
		return nil, status.Error(codes.Unavailable, "not committed")
	case "nil":
		return nil, nil
	case "old":
		return &q.RecordWriteResult{Revision: rev, Durability: q.RecordDurability_RECORD_DURABILITY_LOCAL}, nil
	}
	ack, err := commit()
	if err != nil {
		return nil, err
	}
	switch f.mode {
	case "weak":
		ack.Durability = q.RecordDurability_RECORD_DURABILITY_MEMORY
	case "unspecified":
		ack.Durability = q.RecordDurability_RECORD_DURABILITY_UNSPECIFIED
	case "remote":
		ack.Durability = q.RecordDurability_RECORD_DURABILITY_REMOTE
	case "after":
		return nil, status.Error(codes.DeadlineExceeded, "lost acknowledgement")
	}
	return ack, nil
}

func (f *uncertainSelection) InsertIfAbsentGitSelection(ctx context.Context, req *q.InsertIfAbsentGitSelectionRequest, opts ...grpc.CallOption) (*q.RecordWriteResult, error) {
	return f.outcome(0, func() (*q.RecordWriteResult, error) {
		return f.selectionFixture.InsertIfAbsentGitSelection(ctx, req, opts...)
	})
}

func (f *uncertainSelection) ReplaceIfUnchangedGitSelection(ctx context.Context, req *q.ReplaceIfUnchangedGitSelectionRequest, opts ...grpc.CallOption) (*q.RecordWriteResult, error) {
	return f.outcome(req.GetExpectedRevision(), func() (*q.RecordWriteResult, error) {
		return f.selectionFixture.ReplaceIfUnchangedGitSelection(ctx, req, opts...)
	})
}

func TestSelectionRequiresReconciliation(t *testing.T) {
	for _, write := range []string{"insert", "select", "revoke"} {
		for _, mode := range []string{"before", "after", "nil", "old", "weak", "unspecified", "remote"} {
			t.Run(write+"/"+mode, func(t *testing.T) {
				ctx, c, s, records := selectionOwner(t)
				ref, expected := "other", int64(1)
				switch write {
				case "insert":
					delete(records.rows, "coralabc")
					expected = 0
				case "revoke":
					ref = ""
				}
				f := &uncertainSelection{selectionFixture: records, mode: mode}
				s.records = f
				err := s.update(ctx, c, ref, expected)
				if f.writes != 1 {
					t.Fatalf("%d writes", f.writes)
				}
				if mode == "remote" {
					if err != nil {
						t.Fatal(err)
					}
				} else if !errors.Is(err, errGitSelectionUnconfirmed) || status.Code(err) != codes.Unknown {
					t.Fatalf("uncertain result not flagged: %v", err)
				}
				// Only a conditional revoke at the observed revision fences
				// whatever the uncertain write did.
				s.records = records
				_, rev, err := s.lookup(ctx, c)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.update(ctx, c, "", rev); err != nil {
					t.Fatal(err)
				}
				got, current, err := s.lookup(ctx, c)
				if err != nil || got != "" || current <= rev {
					t.Fatal("revocation fence not confirmed")
				}
			})
		}
	}
}
