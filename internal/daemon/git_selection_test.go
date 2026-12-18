// Copyright (c) 2026 Jody Scott
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/tacplus-dev/doppelganger/tacplus/chassis/servicemanager"
	"github.com/tacplus-dev/doppelganger/tacplus/chassis/spiffe"
	client "github.com/tacplus-dev/doppelganger/tacplus/s2sm/grpc/clients/vservices/query"
	pb "github.com/tacplus-dev/doppelganger/tacplus/types/services/doppelganger"
	"github.com/tacplus-dev/doppelganger/tacplus/types/sys/grpcconfig"
	q "github.com/tacplus-dev/doppelganger/tacplus/types/vservices/query"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

var _ gitSelectionRecords = (*client.RecordMapClient)(nil)

type selectionFixture struct {
	rows          map[string]*q.GetGitSelectionResponse
	calls         int
	beforeReplace func()
	beforeInsert  func()
}

func (f *selectionFixture) GetGitSelection(_ context.Context, req *q.GetGitSelectionRequest, _ ...grpc.CallOption) (*q.GetGitSelectionResponse, error) {
	f.calls++
	if req.GetTargetTenant() != "00000001" || req.GetTenantNamespace() != "/tenants/people" {
		return nil, status.Error(codes.PermissionDenied, "route")
	}
	r := f.rows[req.GetXid()]
	if r == nil {
		return nil, status.Error(codes.NotFound, "missing")
	}
	return proto.Clone(r).(*q.GetGitSelectionResponse), nil
}

func (f *selectionFixture) InsertIfAbsentGitSelection(_ context.Context, req *q.InsertIfAbsentGitSelectionRequest, _ ...grpc.CallOption) (*q.RecordWriteResult, error) {
	if f.beforeInsert != nil {
		f.beforeInsert()
	}
	if f.rows[req.GetItem().GetXid()] != nil {
		return nil, status.Error(codes.AlreadyExists, "exists")
	}
	return f.store(req.GetTargetTenant(), req.GetItem(), 0)
}

func (f *selectionFixture) ReplaceIfUnchangedGitSelection(_ context.Context, req *q.ReplaceIfUnchangedGitSelectionRequest, _ ...grpc.CallOption) (*q.RecordWriteResult, error) {
	if f.beforeReplace != nil {
		f.beforeReplace()
	}
	return f.store(req.GetTargetTenant(), req.GetItem(), req.GetExpectedRevision())
}

func (f *selectionFixture) store(tenant string, row *pb.GitSelection, rev int64) (*q.RecordWriteResult, error) {
	f.calls++
	if tenant != "00000001" || row.GetTenantNamespace() != "/tenants/people" {
		return nil, status.Error(codes.PermissionDenied, "route")
	}
	if err := pb.ValidateGitSelectionAtRest(row); err != nil {
		return nil, err
	}
	if rev != f.rows[row.GetXid()].GetRevision() {
		return nil, status.Error(codes.Aborted, "stale")
	}
	f.rows[row.GetXid()] = &q.GetGitSelectionResponse{Item: proto.Clone(row).(*pb.GitSelection), Revision: rev + 1}
	return &q.RecordWriteResult{Revision: rev + 1, Durability: q.RecordDurability_RECORD_DURABILITY_LOCAL}, nil
}

func TestOwnGitSetting(t *testing.T) {
	cfg := &grpcconfig.Config{SpiffeTrustDomain: "example.invalid"}
	ctx := withTargetTenant(t.Context(), "00000001")
	records := &selectionFixture{rows: map[string]*q.GetGitSelectionResponse{}}
	settings := gitSettings{cfg, records}
	person := func(xid string) *servicemanager.Caller {
		owner, err := spiffe.UserRootSpiffeID(cfg.GetSpiffeTrustDomain(), xid)
		if err != nil {
			t.Fatal(err)
		}
		c := asUser(owner)
		c.Token().SetNamespace("/tenants/people")
		return c
	}
	a, b := person("coralabc"), person("tideabcd")
	for _, c := range []*servicemanager.Caller{a, b} {
		ref := "coral"
		if c == b {
			ref = "tide"
		}
		if err := settings.update(ctx, c, ref, 0); err != nil {
			t.Fatal(err)
		}
	}
	check := func(c *servicemanager.Caller, want string, rev int64) {
		t.Helper()
		fresh := gitSettings{cfg, records}
		ref, got, err := fresh.lookup(ctx, c)
		if err != nil || ref != want || got != rev {
			t.Fatalf("selection %q, revision %d, error %v", ref, got, err)
		}
	}
	check(a, "coral", 1)
	check(b, "tide", 1)
	// The reader checks its grant independently of the selected row.
	var calls, grants int
	source := settings.source(func(ctx context.Context, xid, ref string) (gitCheckout, error) {
		calls++
		if xid != "coralabc" || ref != "coral" {
			return gitCheckout{}, fs.ErrPermission
		}
		return gitCheckout{strings.Repeat("a", 40), fstest.MapFS{"fact.md": {Data: []byte("coral only")}}, func(context.Context) bool {
			grants++
			return true
		}}, nil
	})
	load := func(c *servicemanager.Caller) error {
		_, _, err := source.load(ctx, c.Token().GetNamespace(), c.Token().GetPrincipal(), nil)
		return err
	}
	if err := load(a); err != nil || calls != 1 || grants != 1 {
		t.Fatal("live binding did not reach own reader")
	}
	// Nothing is cached: every load resolves and rechecks the grant again.
	if err := load(a); err != nil || calls != 2 || grants != 2 {
		t.Fatal("second load reused the earlier authorization")
	}
	if err := load(b); err != errOwnerGit || calls != 3 || grants != 2 {
		t.Fatal("cross-owner grant accepted")
	}
	if err := settings.update(ctx, a, "", 1); err != nil {
		t.Fatal(err)
	}
	check(a, "", 2)
	if err := load(a); err != errOwnerGit || calls != 3 {
		t.Fatal("revoked selection reached reader")
	}
	if err := settings.update(ctx, a, "coral", 1); err == nil {
		t.Fatal("stale write resurrected revoked binding")
	}
	check(a, "", 2)
	check(b, "tide", 1)
	if err := settings.update(ctx, a, "new", 2); err != nil {
		t.Fatal(err)
	}
	check(a, "new", 3)
	if len(records.rows) != 2 {
		t.Fatal("duplicate owner rows")
	}
	n := records.calls
	if _, _, err := settings.lookup(ctx, nil); err == nil || records.calls != n {
		t.Fatal("missing caller reached storage")
	}
	if _, _, err := settings.lookup(ctx, asUser(a.Token().GetPrincipal())); err == nil || records.calls != n {
		t.Fatal("wrong namespace reached storage")
	}
	if err := settings.update(acmeCtx(), a, "other", 3); err == nil || records.calls != n {
		t.Fatal("foreign route reached storage")
	}
	// A revoke between the read and conditional write must win.
	records.beforeReplace = func() {
		records.beforeReplace = nil
		if err := settings.update(ctx, a, "", 3); err != nil {
			t.Fatal(err)
		}
	}
	if err := settings.update(ctx, a, "old", 3); status.Code(err) != codes.Aborted {
		t.Fatal("concurrent revoke lost")
	}
	check(a, "", 4)
	check(b, "tide", 1)
	records.rows["coralabc"].Item.Owner = b.Token().GetPrincipal()
	if _, _, err := settings.lookup(ctx, a); err == nil {
		t.Fatal("mismatched owner accepted")
	}
	if err := settings.update(ctx, a, "other", 4); err == nil {
		t.Fatal("foreign record overwritten")
	}
	check(b, "tide", 1)
}

func TestRevokeFencesLateSelection(t *testing.T) {
	cfg := &grpcconfig.Config{SpiffeTrustDomain: "example.invalid"}
	ctx := withTargetTenant(t.Context(), "00000001")
	owner, err := spiffe.UserRootSpiffeID(cfg.GetSpiffeTrustDomain(), "coralabc")
	if err != nil {
		t.Fatal(err)
	}
	caller := asUser(owner)
	caller.Token().SetNamespace("/tenants/people")
	for _, tc := range []struct {
		name string
		rev  int64
		race bool
	}{{"empty", 0, false}, {"already revoked", 1, false}, {"racing insert", 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			records := &selectionFixture{rows: map[string]*q.GetGitSelectionResponse{}}
			settings := gitSettings{cfg, records}
			revoke := func(rev int64) {
				if err := settings.update(ctx, caller, "", rev); err != nil {
					t.Fatal(err)
				}
			}
			if tc.rev == 1 {
				records.rows["coralabc"] = &q.GetGitSelectionResponse{Revision: 1, Item: &pb.GitSelection{Xid: "coralabc", Owner: owner, TenantNamespace: "/tenants/people"}}
			}
			if tc.race {
				records.beforeInsert = func() { records.beforeInsert = nil; revoke(0) }
			} else {
				revoke(tc.rev)
			}
			if err := settings.update(ctx, caller, "coral", tc.rev); status.Code(err) != codes.Aborted {
				t.Fatalf("late selection: %v", err)
			}
			ref, got, err := settings.lookup(ctx, caller)
			if err != nil || ref != "" || got <= tc.rev {
				t.Fatalf("revocation lost: revision %d, error %v", got, err)
			}
		})
	}
	t.Run("unavailable store", func(t *testing.T) {
		if _, _, err := (gitSettings{cfg: cfg}).lookup(ctx, caller); err != errOwnerGit {
			t.Fatal("missing store accepted")
		}
	})
}
