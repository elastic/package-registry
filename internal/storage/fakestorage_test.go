// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"io"
	"os"
	"runtime"
	"testing"

	"cloud.google.com/go/storage"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepareFakeServer(t *testing.T) {
	// given
	indexFile := "../../storage/testdata/search-index-all-full.json"
	testIndexFile, err := os.ReadFile(indexFile)
	require.NoErrorf(t, err, "index file should be present in testdata")

	// when
	fs := PrepareFakeServer(t, indexFile)
	defer fs.Stop()

	client := ClientNoAuth(fs)

	// then
	require.NotNil(t, client, "client should be initialized")

	aCursor := readObject(t, client.Bucket(FakePackageStorageBucketInternal).Object(cursorStoragePath))
	assert.Equal(t, []byte(`{"current":"1"}`), aCursor)
	anIndex := readObject(t, client.Bucket(FakePackageStorageBucketInternal).Object(joinObjectPaths(v2MetadataStoragePath, "1", searchIndexAllFile)))
	assert.Equal(t, testIndexFile, anIndex)
}

// TestClientNoAuthStreamsObjects checks that clients returned for the fake
// server stream object downloads instead of buffering them whole. Benchmarks
// load indexes of hundreds of MiB through these clients: buffering would add
// allocations and live heap that production, which streams from GCS, never has.
func TestClientNoAuthStreamsObjects(t *testing.T) {
	const indexFile = "../../storage/testdata/search-index-all-full.json"
	indexInfo, err := os.Stat(indexFile)
	require.NoError(t, err, "index file should be present in testdata")
	indexSize := uint64(indexInfo.Size())

	// Reading the object in 32 KiB chunks needs a few buffers; buffering the
	// whole response needs at least the size of the object.
	// TotalAlloc counts the allocations of the whole process, those of the
	// fake server included, so don't make this test parallel: Go runs it
	// alone while it isn't. Streaming allocates about 180 KB, far below the
	// limit; the in-process client allocated more than 60 MB.
	maxAllocated := indexSize / 4

	t.Run("prepared server", func(t *testing.T) {
		fs := PrepareFakeServer(t, indexFile)
		t.Cleanup(fs.Stop)
		client := ClientNoAuth(fs)

		object := client.Bucket(FakePackageStorageBucketInternal).Object(joinObjectPaths(v2MetadataStoragePath, "1", searchIndexAllFile))
		read, allocated := discardObject(t, object)
		assert.Equal(t, indexSize, read, "the whole object should be read")
		assert.Less(t, allocated, maxAllocated, "reading a %d bytes object should not buffer it", indexSize)
	})

	t.Run("updated server", func(t *testing.T) {
		fs := PrepareFakeServer(t, indexFile)
		fs, client := UpdateFakeServer(t, fs, "2", indexFile)
		t.Cleanup(fs.Stop)

		object := client.Bucket(FakePackageStorageBucketInternal).Object(joinObjectPaths(v2MetadataStoragePath, "2", searchIndexAllFile))
		read, allocated := discardObject(t, object)
		assert.Equal(t, indexSize, read, "the whole object should be read")
		assert.Less(t, allocated, maxAllocated, "reading a %d bytes object should not buffer it", indexSize)
	})
}

func TestClientNoAuthRejectsNonLoopbackServers(t *testing.T) {
	cases := []struct {
		name        string
		externalURL string
	}{
		{name: "real GCS", externalURL: "https://storage.googleapis.com"},
		{name: "host name", externalURL: "http://localhost:4443"},
		{name: "non-loopback IP address", externalURL: "http://192.0.2.1:4443"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server, err := fakestorage.NewServerWithOptions(fakestorage.Options{
				NoListener:  true,
				ExternalURL: c.externalURL,
			})
			require.NoError(t, err)
			t.Cleanup(server.Stop)

			assert.Panics(t, func() { ClientNoAuth(server) })
		})
	}
}

// discardObject reads the whole object and returns the number of bytes read
// and the bytes allocated by the process while reading it.
func discardObject(t *testing.T, handle *storage.ObjectHandle) (read, allocated uint64) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	reader, err := handle.NewReader(t.Context())
	require.NoErrorf(t, err, "can't initialize reader for object %s", handle.ObjectName())
	n, err := io.Copy(io.Discard, reader)
	assert.NoErrorf(t, err, "reading object %s failed", handle.ObjectName())
	assert.NoError(t, reader.Close())

	runtime.ReadMemStats(&after)
	allocated = after.TotalAlloc - before.TotalAlloc
	t.Logf("Read %d bytes of object %s, allocated %d bytes.", n, handle.ObjectName(), allocated)
	return uint64(n), allocated
}

func readObject(t *testing.T, handle *storage.ObjectHandle) []byte {
	reader, err := handle.NewReader(t.Context())
	require.NoErrorf(t, err, "can't initialize reader for object %s", handle.ObjectName())
	content, err := io.ReadAll(reader)
	require.NoErrorf(t, err, "io.ReadAll failed for object %s", handle.ObjectName())
	return content
}
