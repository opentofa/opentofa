// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// DefaultWorkspace is the workspace whose state is where it is without workspaces.
const DefaultWorkspace = "default"

const workspacesName = "workspaces"

// The name of a workspace is also the one of a directory.
var workspacePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,89}$`)

// IsWorkspace tells whether a text can be the name of a workspace.
func IsWorkspace(name string) bool { return workspacePattern.MatchString(name) }

// WorkspaceHome returns the directory next to which the state of a workspace of a
// configuration is.
func WorkspaceHome(configuration, name string) string {
	if name == DefaultWorkspace {
		return configuration
	}
	return filepath.Join(configuration, Directory, workspacesName, name)
}

// WorkspaceAt returns the workspace whose home is a directory, and the configuration it
// is one of.
func WorkspaceAt(home string) (configuration, name string) {
	parent, name := filepath.Split(filepath.Clean(home))
	above, ok := strings.CutSuffix(filepath.Clean(parent), string(filepath.Separator)+filepath.Join(Directory, workspacesName))
	if !ok && filepath.Clean(parent) == filepath.Join(Directory, workspacesName) {
		above, ok = ".", true
	}
	if !ok || !IsWorkspace(name) {
		return home, DefaultWorkspace
	}
	return above, name
}

// Workspace returns the place of the state of a workspace, nil on this computer.
func (b *Bucket) Workspace(name string) *Bucket {
	if b == nil || name == DefaultWorkspace {
		return b
	}
	place := *b
	place.Path += "/" + workspacesName + "/" + name
	return &place
}

// Workspaces returns the names of the workspaces of a configuration: the default one,
// those that this computer knows and those that have a state in the bucket, if any.
func Workspaces(configuration, keyFile string, bucket *Bucket) ([]string, error) {
	names := []string{DefaultWorkspace}
	entries, err := os.ReadDir(filepath.Dir(WorkspaceHome(configuration, "any")))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if name := entry.Name(); entry.IsDir() && IsWorkspace(name) && name != DefaultWorkspace {
			names = append(names, name)
		}
	}
	if bucket != nil {
		store, err := NewBucketStore("", keyFile, *bucket)
		if err != nil {
			return nil, err
		}
		there, err := store.files.(*bucketFiles).workspaces()
		if err != nil {
			return nil, err
		}
		names = append(names, there...)
	}
	slices.Sort(names[1:])
	return slices.Compact(names), nil
}

// workspaces returns the workspaces that have a state in a bucket. The lock of one that
// was deleted may be left.
func (b *bucketFiles) workspaces() (names []string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	prefix := *b.key(workspacesName + "/")
	pages := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{Bucket: &b.Bucket.Bucket, Prefix: &prefix, Delimiter: aws.String("/")})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, b.failure(workspacesName, err)
		}
		for _, one := range page.CommonPrefixes {
			name := strings.TrimSuffix(strings.TrimPrefix(aws.ToString(one.Prefix), prefix), "/")
			if !IsWorkspace(name) || name == DefaultWorkspace {
				continue
			}
			for _, inClear := range []bool{false, true} {
				tag, err := b.version(workspacesName + "/" + name + "/" + stateName(inClear))
				if err != nil {
					return nil, err
				}
				if tag != "" {
					names = append(names, name)
					break
				}
			}
		}
	}
	return names, nil
}

// Home returns the directory next to which the state is.
func (s *Store) Home() string { return filepath.Dir(s.dir) }

// Drop deletes a state, its contents and its history, and all that this computer keeps for it, but
// nothing of what it manages. The store must be locked.
func (s *Store) Drop() error {
	names := []string{fileName, clearName}
	for _, directory := range []string{contentsName, historyName} {
		more, err := s.files.list(directory)
		if err != nil {
			return err
		}
		names = append(names, more...)
	}
	// Without its state, an interrupted command leaves nothing that is used.
	for _, name := range names {
		if err := s.files.remove(name); err != nil {
			return err
		}
	}
	return os.RemoveAll(s.dir)
}
