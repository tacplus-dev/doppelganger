// Copyright (c) 2026 Jody Scott
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// Nil source selects the existing upload path. A selected source without
// a reader means Git is unavailable, including after configuration reload.
type ownerSource struct {
	checkout func(context.Context, string, string) (string, fs.FS, error)
	// Set when a revocable selection chooses the checkout. A tree that
	// arrives without its selection recheck is then refused.
	revocable bool
}

var errOwnerGit = errors.New("owner Git knowledge unavailable; retry later")

// Resolve once per answer, before any provider retries. An unavailable
// binding must never fall back to a shared tenant document or prior checkout.
func (e *Engine) knowledge(ctx context.Context, sess *Session) (string, string, error) {
	if e.ownerGit == nil {
		repo, err := e.Contexts.Load(ctx, sess.Tenant, sess.Owner)
		return repo, "", err
	}
	return e.ownerGit.load(ctx, sess.Tenant, sess.Owner, nil)
}

// A nil path list selects all owner Markdown for normal answers. Panels
// require a nonempty list and see only the configured principles.
func (g *ownerSource) load(ctx context.Context, tenant, owner string, paths []string) (string, string, error) {
	if g.checkout == nil || tenant == "" || owner == "" {
		return "", "", errOwnerGit
	}
	revision, tree, err := g.checkout(ctx, tenant, owner)
	if err != nil || tree == nil || (len(revision) != 40 && len(revision) != 64) {
		return "", "", errOwnerGit
	}
	if _, err := hex.DecodeString(revision); err != nil {
		return "", "", errOwnerGit
	}

	// Match ContextFile's Markdown-only input and per-file limit. This is
	// an immutable checkout, with no Git metadata or linked files as input.
	var repo strings.Builder
	files := 0
	err = fs.WalkDir(tree, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".md") || (paths != nil && !underAny(path, paths)) {
			return nil
		}
		if !entry.Type().IsRegular() || !validContextPath(path) || files >= maxContextDocuments {
			return errOwnerGit
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return errOwnerGit
		}
		content, err := fs.ReadFile(tree, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(&repo, "<file path=%q>\n%s\n</file>\n\n", path, content)
		files++
		return nil
	})
	// Recheck the selection after the last read and before reporting
	// anything about the tree, including missing panel principles.
	if selected, ok := tree.(selectedTree); ok {
		if !selected.current(ctx) {
			return "", "", errOwnerGit
		}
	} else if g.revocable {
		return "", "", errOwnerGit
	}
	// The RPC reports this error to the caller. Never echo a filesystem
	// path, remote location, or adapter error.
	if err == nil && files == 0 && paths != nil {
		return "", "", errNoPrinciples
	}
	if err != nil || files == 0 {
		return "", "", errOwnerGit
	}
	return repo.String(), revision, nil
}
