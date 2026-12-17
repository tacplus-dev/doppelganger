// Copyright (c) 2026 Jody Scott
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"io/fs"

	"github.com/tacplus-dev/doppelganger/tacplus/chassis/spiffe"
	"github.com/tacplus-dev/doppelganger/tacplus/types/services/kernel"
	"github.com/tacplus-dev/doppelganger/tacplus/types/sys/grpcconfig"
)

// peopleGitSource narrows the authenticated session or panel owner to a
// People XID. The reader must resolve and verify that XID's current private
// repository on every call. A missing reader cannot select upload mode.
func peopleGitSource(cfg *grpcconfig.Config, read func(context.Context, string) (string, fs.FS, error)) *ownerSource {
	domain := cfg.GetSpiffeTrustDomain()
	return &ownerSource{checkout: func(ctx context.Context, ns, owner string) (string, fs.FS, error) {
		xid, err := peopleXID(ctx, domain, ns, owner)
		if err != nil || read == nil {
			return "", nil, errOwnerGit
		}
		return read(ctx, xid)
	}}
}

// The generated route check binds the request to this instance. The
// caller's namespace and root principal come from the authenticated token.
func peopleXID(ctx context.Context, domain, ns, owner string) (string, error) {
	// Kernel's TenantIds.PEOPLE and PeopleTenant.NAME are independent of
	// the human principal, which exists outside any tenant.
	if domain == "" || targetTenant(ctx) != "00000001" || ns != "/tenants/people" {
		return "", errOwnerGit
	}
	id, err := spiffe.ParseSpiffeID(owner)
	if err != nil {
		return "", errOwnerGit
	}
	root, err := spiffe.UserRootSpiffeID(domain, id.SubjectPath)
	if err != nil || root != owner || kernel.ValidatePerson(&kernel.Person{Xid: id.SubjectPath}) != nil {
		return "", errOwnerGit
	}
	return id.SubjectPath, nil
}
