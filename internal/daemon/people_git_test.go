// Copyright (c) 2026 Jody Scott
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tacplus-dev/doppelganger/tacplus/chassis/spiffe"
	"github.com/tacplus-dev/doppelganger/tacplus/types/sys/grpcconfig"
)

func TestPeopleGitOwner(t *testing.T) {
	const tenant, ns = "00000001", "/tenants/people"
	cfg := &grpcconfig.Config{SpiffeTrustDomain: "example.invalid"}
	ctx := withTargetTenant(t.Context(), tenant)
	roots := map[string]string{}
	revisions := map[string]string{}
	for _, xid := range []string{"coralabc", "tideabcd"} {
		root := t.TempDir()
		fixtureGit(t, root, "", "init", "-q")
		if err := os.WriteFile(filepath.Join(root, "boat.md"), []byte("fact-"+xid), 0600); err != nil {
			t.Fatal(err)
		}
		fixtureGit(t, root, "", "add", "boat.md")
		fixtureGit(t, root, "", "commit", "-q", "-m", "offline")
		revisions[xid] = fixtureGit(t, root, "", "rev-parse", "HEAD")
		roots[xid] = root
	}
	calls := 0
	read := func(ctx context.Context, xid string) (string, fs.FS, error) {
		calls++
		root, ok := roots[xid]
		if !ok {
			return "", nil, fs.ErrNotExist
		}
		return fixtureCheckout(t, root, t.TempDir())
	}
	src := peopleGitSource(cfg, read)
	for xid := range roots {
		owner, err := spiffe.UserRootSpiffeID(cfg.GetSpiffeTrustDomain(), xid)
		if err != nil {
			t.Fatal(err)
		}
		caller := asUser(owner)
		caller.Token().SetNamespace(ns)
		user, namespace, err := callerIdentity(caller)
		if err != nil {
			t.Fatal(err)
		}
		text, revision, err := src.load(ctx, namespace, user, nil)
		if err != nil || revision != revisions[xid] || !strings.Contains(text, "fact-"+xid) || strings.Count(text, "fact-") != 1 {
			t.Fatalf("wrong Git snapshot for %s: revision %q, error %v", xid, revision, err)
		}
	}
	const owner = "spiffe://example.invalid/users/coralabc"
	for i, bad := range []struct {
		source    *ownerSource
		ctx       context.Context
		ns, owner string
	}{
		{src, t.Context(), ns, owner}, {src, acmeCtx(), ns, owner}, {src, ctx, acme, owner},
		{src, ctx, ns, "spiffe://other.invalid/users/coralabc"},
		{src, ctx, ns, "spiffe://example.invalid/tenants/people/users/coralabc"},
		{src, ctx, ns, "spiffe://example.invalid/tenants/people/clients/coralabc"},
		{src, ctx, ns, "spiffe://example.invalid/users/"},
		{src, ctx, ns, "spiffe://example.invalid/users/coralabc/"},
		{src, ctx, ns, "spiffe://example.invalid/users/coralabc/other"},
		{src, ctx, ns, "spiffe://example.invalid/users/.."},
		{peopleGitSource(&grpcconfig.Config{}, read), ctx, ns, "spiffe:///users/coralabc"},
		{src, ctx, ns, "coralabc"}, {src, ctx, ns, "spiffe://example.invalid/users/" + strings.Repeat("a", 129)},
		{peopleGitSource(nil, read), ctx, ns, owner}, {peopleGitSource(cfg, nil), ctx, ns, owner},
	} {
		if _, _, err := bad.source.load(bad.ctx, bad.ns, bad.owner, nil); err != errOwnerGit || calls != 2 {
			t.Fatalf("case %d reached lookup or was accepted: %v", i, err)
		}
	}
	delete(roots, "coralabc")
	if _, _, err := src.load(ctx, ns, owner, nil); err != errOwnerGit || calls != 3 {
		t.Fatal("revoked selection reused")
	}
}
