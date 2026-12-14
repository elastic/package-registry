// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"encoding/json"
	"strings"
	"testing"

	"cloud.google.com/go/storage"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func newDeltaServer(t *testing.T, deltaJSON string) (*fakestorage.Server, *storage.Client) {
	t.Helper()
	server := fakestorage.NewServer([]fakestorage.Object{
		{
			ObjectAttrs: fakestorage.ObjectAttrs{
				BucketName: FakePackageStorageBucketInternal,
				Name:       joinObjectPaths(v2MetadataStoragePath, "1", searchIndexDeltaFile),
				Md5Hash:    fakeObjectMD5Hash,
			},
			Content: []byte(deltaJSON),
		},
	})
	t.Cleanup(server.Stop)
	return server, ClientNoAuth(server)
}

func TestLoadSearchIndexDelta_ParsesAdded(t *testing.T) {
	server, client := newDeltaServer(t, `{"added":[{"package_manifest":{"name":"mypkg","version":"1.0.0","type":"integration"}}],"updated":[],"removed":[]}`)

	delta, err := loadSearchIndexDelta(t.Context(), zap.NewNop(), client, FakePackageStorageBucketInternal, "", cursor{Current: "1"})
	require.NoError(t, err)
	require.Len(t, delta.Added, 1)
	assert.Equal(t, "mypkg", delta.Added[0].PackageManifest.Name)
	assert.Equal(t, "1.0.0", delta.Added[0].PackageManifest.Version)
	assert.Empty(t, delta.Updated)
	assert.Empty(t, delta.Removed)
	_ = server
}

func TestLoadSearchIndexDelta_ParsesUpdated(t *testing.T) {
	server, client := newDeltaServer(t, `{"added":[],"updated":[{"package_manifest":{"name":"mypkg","version":"2.0.0","type":"integration"}}],"removed":[]}`)

	delta, err := loadSearchIndexDelta(t.Context(), zap.NewNop(), client, FakePackageStorageBucketInternal, "", cursor{Current: "1"})
	require.NoError(t, err)
	assert.Empty(t, delta.Added)
	require.Len(t, delta.Updated, 1)
	assert.Equal(t, "mypkg", delta.Updated[0].PackageManifest.Name)
	assert.Equal(t, "2.0.0", delta.Updated[0].PackageManifest.Version)
	assert.Empty(t, delta.Removed)
	_ = server
}

func TestLoadSearchIndexDelta_ParsesRemoved(t *testing.T) {
	server, client := newDeltaServer(t, `{"added":[],"updated":[],"removed":[{"name":"oldpkg","version":"1.0.0"}]}`)

	delta, err := loadSearchIndexDelta(t.Context(), zap.NewNop(), client, FakePackageStorageBucketInternal, "", cursor{Current: "1"})
	require.NoError(t, err)
	assert.Empty(t, delta.Added)
	assert.Empty(t, delta.Updated)
	require.Len(t, delta.Removed, 1)
	assert.Equal(t, "oldpkg", delta.Removed[0].Name)
	assert.Equal(t, "1.0.0", delta.Removed[0].Version)
	_ = server
}

func TestLoadSearchIndexDelta_AllFields(t *testing.T) {
	server, client := newDeltaServer(t, `{
		"added":[{"package_manifest":{"name":"newpkg","version":"1.0.0","type":"integration"}}],
		"updated":[{"package_manifest":{"name":"existpkg","version":"2.1.0","type":"integration"}}],
		"removed":[{"name":"oldpkg","version":"1.0.0"}]
	}`)

	delta, err := loadSearchIndexDelta(t.Context(), zap.NewNop(), client, FakePackageStorageBucketInternal, "", cursor{Current: "1"})
	require.NoError(t, err)
	require.Len(t, delta.Added, 1)
	require.Len(t, delta.Updated, 1)
	require.Len(t, delta.Removed, 1)
	assert.Equal(t, "newpkg", delta.Added[0].PackageManifest.Name)
	assert.Equal(t, "existpkg", delta.Updated[0].PackageManifest.Name)
	assert.Equal(t, "oldpkg", delta.Removed[0].Name)
	_ = server
}

func TestLoadSearchIndexDelta_KeyOrderAndUnknownField(t *testing.T) {
	server, client := newDeltaServer(t, `{
		"removed":[{"name":"oldpkg","version":"1.0.0"}],
		"extra":{"ignored":true},
		"updated":[{"package_manifest":{"name":"existpkg","version":"2.1.0","type":"integration"}}],
		"added":[{"package_manifest":{"name":"newpkg","version":"1.0.0","type":"integration"}}]
	}`)

	delta, err := loadSearchIndexDelta(t.Context(), zap.NewNop(), client, FakePackageStorageBucketInternal, "", cursor{Current: "1"})
	require.NoError(t, err)
	require.Len(t, delta.Added, 1)
	require.Len(t, delta.Updated, 1)
	require.Len(t, delta.Removed, 1)
	assert.Equal(t, "newpkg", delta.Added[0].PackageManifest.Name)
	assert.Equal(t, "existpkg", delta.Updated[0].PackageManifest.Name)
	assert.Equal(t, "oldpkg", delta.Removed[0].Name)
	_ = server
}

// TestDecodeSearchIndexDelta_MatchesDecode checks that streaming the delta
// accepts and rejects the same documents as decoding it in one go did, so that
// a malformed file still makes the indexer fall back to a full sync.
func TestDecodeSearchIndexDelta_MatchesDecode(t *testing.T) {
	const pkg = `{"package_manifest":{"name":"p","version":"1.0.0","type":"integration"}}`
	const otherPkg = `{"package_manifest":{"name":"q","version":"2.0.0","type":"integration"}}`
	cases := []struct {
		name                    string
		body                    string
		wantErr                 bool
		added, updated, removed int
	}{
		{name: "all fields", body: `{"added":[` + pkg + `],"updated":[` + pkg + `],"removed":[{"name":"r","version":"1"}]}`, added: 1, updated: 1, removed: 1},
		{name: "empty object", body: `{}`},
		{name: "literal null", body: `null`},
		{name: "null arrays", body: `{"added":null,"updated":null,"removed":null}`},
		{name: "unknown fields", body: `{"version":3,"extra":{"a":[1]},"added":[` + pkg + `]}`, added: 1},
		{name: "case-insensitive keys", body: `{"Added":[` + pkg + `],"UPDATED":[` + pkg + `]}`, added: 1, updated: 1},
		{name: "repeated key replaces earlier list", body: `{"added":[` + pkg + `,` + pkg + `],"added":[` + otherPkg + `]}`, added: 1},
		{name: "trailing data ignored", body: `{"added":[]} trailing`},
		{name: "empty file", body: ``, wantErr: true},
		{name: "whitespace only", body: " \n", wantErr: true},
		{name: "top-level array", body: `[` + pkg + `]`, wantErr: true},
		{name: "truncated after array", body: `{"added":[` + pkg + `]`, wantErr: true},
		{name: "truncated after comma", body: `{"added":[` + pkg + `],`, wantErr: true},
		{name: "truncated inside array", body: `{"added":[` + pkg, wantErr: true},
		{name: "array field is object", body: `{"added":{}}`, wantErr: true},
		{name: "invalid element", body: `{"removed":[1]}`, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var want SearchIndexDelta
			wantErr := json.NewDecoder(strings.NewReader(c.body)).Decode(&want)
			assert.Equal(t, c.wantErr, wantErr != nil, "unexpected result from json.Decoder.Decode: %v", wantErr)

			delta, err := decodeSearchIndexDelta(json.NewDecoder(strings.NewReader(c.body)))
			if c.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, delta)
			// nil and empty slices are equivalent for the indexer, which only ranges over them.
			assert.Equal(t, nilIfEmpty(want), nilIfEmpty(*delta))
			assert.Len(t, delta.Added, c.added)
			assert.Len(t, delta.Updated, c.updated)
			assert.Len(t, delta.Removed, c.removed)
		})
	}
}

func nilIfEmpty(d SearchIndexDelta) SearchIndexDelta {
	if len(d.Added) == 0 {
		d.Added = nil
	}
	if len(d.Updated) == 0 {
		d.Updated = nil
	}
	if len(d.Removed) == 0 {
		d.Removed = nil
	}
	return d
}

func TestLoadSearchIndexDelta_MissingFile_ReturnsError(t *testing.T) {
	server := fakestorage.NewServer([]fakestorage.Object{})
	t.Cleanup(server.Stop)
	client := ClientNoAuth(server)

	_, err := loadSearchIndexDelta(t.Context(), zap.NewNop(), client, FakePackageStorageBucketInternal, "", cursor{Current: "1"})
	require.Error(t, err)
	assert.ErrorIs(t, err, storage.ErrObjectNotExist)
}
