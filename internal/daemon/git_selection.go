// Copyright (c) 2026 Jody Scott
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/tacplus-dev/doppelganger/tacplus/chassis/servicemanager"
	"github.com/tacplus-dev/doppelganger/tacplus/chassis/spiffe"
	pb "github.com/tacplus-dev/doppelganger/tacplus/types/services/doppelganger"
	"github.com/tacplus-dev/doppelganger/tacplus/types/sys/grpcconfig"
	q "github.com/tacplus-dev/doppelganger/tacplus/types/vservices/query"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Match the generated service manager client used by the other record stores.
type gitSelectionRecords interface {
	GetGitSelection(context.Context, *q.GetGitSelectionRequest, ...grpc.CallOption) (*q.GetGitSelectionResponse, error)
	InsertIfAbsentGitSelection(context.Context, *q.InsertIfAbsentGitSelectionRequest, ...grpc.CallOption) (*q.RecordWriteResult, error)
	ReplaceIfUnchangedGitSelection(context.Context, *q.ReplaceIfUnchangedGitSelectionRequest, ...grpc.CallOption) (*q.RecordWriteResult, error)
}

// A write that may or may not have landed. A read alone cannot settle it,
// since a timed out append can still land afterwards.
var errGitSelectionUnconfirmed = errors.New("Git selection unconfirmed; fence with a conditional revoke before any retry")

type gitSettings struct {
	cfg     *grpcconfig.Config
	records gitSelectionRecords
}

func (s gitSettings) identity(ctx context.Context, c *servicemanager.Caller) (string, error) {
	owner, ns, err := callerIdentity(c)
	if err != nil {
		return "", err
	}
	return peopleXID(ctx, s.cfg.GetSpiffeTrustDomain(), ns, owner)
}

func (s gitSettings) lookup(ctx context.Context, c *servicemanager.Caller) (string, int64, error) {
	xid, err := s.identity(ctx, c)
	if err != nil {
		return "", 0, err
	}
	row, rev, err := s.read(ctx, xid)
	return row.GetBindingRef(), rev, err
}

// read only receives an XID derived from the authenticated owner.
func (s gitSettings) read(ctx context.Context, xid string) (*pb.GitSelection, int64, error) {
	if s.records == nil {
		return nil, 0, errOwnerGit
	}
	owner, err := spiffe.UserRootSpiffeID(s.cfg.GetSpiffeTrustDomain(), xid)
	if err != nil {
		return nil, 0, errOwnerGit
	}
	row := &pb.GitSelection{Xid: xid, Owner: owner, TenantNamespace: "/tenants/people"}
	resp, err := s.records.GetGitSelection(ctx, &q.GetGitSelectionRequest{Xid: xid, TenantNamespace: row.TenantNamespace, TargetTenant: targetTenant(ctx), TraceId: traceID(ctx)})
	if status.Code(err) == codes.NotFound {
		return row, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	item := resp.GetItem()
	if resp.GetRevision() <= 0 || item.GetXid() != xid || item.GetOwner() != owner || item.GetTenantNamespace() != row.TenantNamespace || pb.ValidateGitSelectionAtRest(item) != nil {
		return nil, 0, errOwnerGit
	}
	row.BindingRef = item.GetBindingRef()
	return row, resp.GetRevision(), nil
}

// Only an owner-authorized resolver may supply a reference. Empty revokes.
// Never retry an old selection over a newer revocation.
func (s gitSettings) update(ctx context.Context, c *servicemanager.Caller, ref string, expected int64) error {
	xid, err := s.identity(ctx, c)
	if err != nil {
		return err
	}
	row, rev, err := s.read(ctx, xid)
	if err != nil {
		return err
	}
	if expected != rev {
		return status.Error(codes.Aborted, "Git selection changed")
	}
	// Even the first or a repeated revoke must fence a pending selection.
	row.BindingRef = ref
	row.TraceId = traceID(ctx)
	if err := pb.ValidateGitSelectionAtRest(row); err != nil {
		return err
	}
	var ack *q.RecordWriteResult
	if rev == 0 {
		ack, err = s.records.InsertIfAbsentGitSelection(ctx, &q.InsertIfAbsentGitSelectionRequest{Item: row, TargetTenant: targetTenant(ctx), TraceId: traceID(ctx)})
	} else {
		ack, err = s.records.ReplaceIfUnchangedGitSelection(ctx, &q.ReplaceIfUnchangedGitSelectionRequest{Item: row, Expected: &q.ReplaceIfUnchangedGitSelectionRequest_ExpectedRevision{ExpectedRevision: rev}, TargetTenant: targetTenant(ctx), TraceId: traceID(ctx)})
	}
	// The generated client never retries a write, so a conflict is definite.
	if code := status.Code(err); code == codes.Aborted || code == codes.AlreadyExists {
		return status.Error(codes.Aborted, "Git selection changed")
	}
	// Anything else short of a durable, newer acknowledgement may have
	// landed. It is never resubmitted here.
	if err != nil {
		return fmt.Errorf("%w: %v", errGitSelectionUnconfirmed, err)
	}
	durable := ack.GetDurability() == q.RecordDurability_RECORD_DURABILITY_LOCAL || ack.GetDurability() == q.RecordDurability_RECORD_DURABILITY_REMOTE
	if ack.GetRevision() <= rev || !durable {
		return errGitSelectionUnconfirmed
	}
	return nil
}

// selectedTree carries the selection a checkout was resolved from, so each
// load rechecks its own revision. Files are only reached through Open.
type selectedTree struct {
	fs.FS
	current func(context.Context) bool
}

// gitCheckout is the trusted resolver's answer for one read. The resolver
// authorizes the (XID, reference) pair itself on every call, since the
// selection is only a pointer. granted reports whether that authorization
// still holds; it runs after the last file read, like the selection recheck.
// It is skipped once the selection has changed, so it must have no effects.
type gitCheckout struct {
	commit  string
	tree    fs.FS
	granted func(context.Context) bool
}

func (s gitSettings) source(resolve func(context.Context, string, string) (gitCheckout, error)) *ownerSource {
	source := peopleGitSource(s.cfg, func(ctx context.Context, xid string) (string, fs.FS, error) {
		row, expected, err := s.read(ctx, xid)
		if err != nil || row.GetBindingRef() == "" || resolve == nil {
			return "", nil, errOwnerGit
		}
		checkout, err := resolve(ctx, xid, row.BindingRef)
		if err != nil || checkout.tree == nil || checkout.granted == nil {
			return "", nil, errOwnerGit
		}
		return checkout.commit, selectedTree{checkout.tree, func(ctx context.Context) bool {
			latest, revision, err := s.read(ctx, xid)
			return err == nil && revision == expected && latest.GetBindingRef() == row.BindingRef && checkout.granted(ctx)
		}}, nil
	})
	source.revocable = true
	return source
}
