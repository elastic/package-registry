// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"testing"

	"cloud.google.com/go/storage"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"

	"github.com/elastic/package-registry/internal/database"
)

const FakePackageStorageBucketInternal = "fake-package-storage-internal"

// fakeObjectMD5Hash is a placeholder MD5 digest (16 zero bytes, base64-encoded)
// used to pre-populate ObjectAttrs.Md5Hash on the fake objects we hand to
// fake-gcs-server.
//
// fake-gcs-server's backends only compute a real MD5 hash of the object
// content when Md5Hash is empty (see addObject in
// github.com/fsouza/fake-gcs-server/internal/backend), and that computation
// panics under strict FIPS 140-3 enforcement (GODEBUG=fips140=only) since MD5
// isn't an approved algorithm. The value itself is never inspected: the real
// cloud.google.com/go/storage client explicitly ignores the MD5 hash on
// reads, and package-registry never reads ObjectAttrs.Md5Hash/Etag.
var fakeObjectMD5Hash = base64.StdEncoding.EncodeToString(make([]byte, 16))

func RunFakeServerOnHostPort(indexPath, host string, port uint16) (*fakestorage.Server, error) {
	indexContent, err := os.ReadFile(indexPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read index file %s: %w", indexPath, err)
	}

	const firstRevision = "1"
	serverObjects, _, err := PrepareServerObjects(firstRevision, indexContent)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare server objects: %w", err)
	}
	return fakestorage.NewServerWithOptions(fakestorage.Options{
		InitialObjects: serverObjects,
		Host:           host,
		Port:           port,
		Scheme:         "http",
	})
}

func CreateFakeIndexerOptions(db, swapDb database.Repository) (IndexerOptions, error) {
	fakeIndexerOptions := IndexerOptions{
		PackageStorageBucketInternal: "gs://" + FakePackageStorageBucketInternal,
		WatchInterval:                0,
		Database:                     db,
		SwapDatabase:                 swapDb,
	}
	return fakeIndexerOptions, nil
}

func PrepareFakeServer(tb testing.TB, indexPath string) *fakestorage.Server {
	indexContent, err := os.ReadFile(indexPath)
	require.NoError(tb, err, "index file must be populated")

	const firstRevision = "1"
	serverObjects, numPackages, err := PrepareServerObjects(firstRevision, indexContent)
	require.NoError(tb, err, "failed to prepare server objects")
	tb.Logf("Prepared %d packages with total %d server objects.", numPackages, len(serverObjects))
	return NewFakeServer(tb, serverObjects)
}

// fakeServerHost is the host the fake servers of NewFakeServer listen on.
const fakeServerHost = "127.0.0.1"

// NewFakeServer starts a fake GCS server with the given objects for tests and
// benchmarks. It listens on a random port of the loopback interface with plain
// HTTP. Use ClientNoAuth to get a client for it.
//
// Every object must have Md5Hash set, for example to fakeObjectMD5Hash:
// otherwise the server computes the MD5 of its content, which panics with
// GODEBUG=fips140=only (mage testFIPS).
func NewFakeServer(tb testing.TB, objects []fakestorage.Object) *fakestorage.Server {
	server, err := fakestorage.NewServerWithOptions(fakestorage.Options{
		InitialObjects: objects,
		Scheme:         "http",
		// fake-gcs-server serves path-style XML API reads, the ones the storage
		// client does by default (as in production), only for requests to its
		// public host. A public host without port matches any port.
		PublicHost: fakeServerHost,
	})
	require.NoError(tb, err, "failed to start fake GCS server")

	serverURL, err := url.Parse(server.URL())
	require.NoError(tb, err, "failed to parse fake GCS server URL")
	require.Equal(tb, fakeServerHost, serverURL.Hostname(), "fake GCS server must listen on its public host")
	return server
}

// ClientNoAuth returns a GCS client without authentication for a server
// created by NewFakeServer.
//
// The client talks to the server through its listener, so object downloads are
// streamed as they are in production. The client returned by
// fakestorage.Server.HTTPClient doesn't use the listener: it serves each request
// in-process and buffers the whole response first, which allocates several
// times the size of the object and keeps it in memory while it is read.
//
// The client only connects to the server's address, and only if that is a
// loopback IP address, so a misconfigured client or server can never reach the
// real GCS.
func ClientNoAuth(server *fakestorage.Server) *storage.Client {
	serverURL, err := url.Parse(server.URL())
	if err != nil {
		panic(err)
	}
	// server.URL() is the server's external URL when it has one: check the
	// address too, not only that the client dials the same address.
	if ip := net.ParseIP(serverURL.Hostname()); ip == nil || !ip.IsLoopback() {
		panic(fmt.Sprintf("fake GCS client only supports servers on a loopback IP address, got %q", server.URL()))
	}
	serverAddress := serverURL.Host

	var dialer net.Dialer
	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if address != serverAddress {
					return nil, fmt.Errorf("fake GCS client only connects to %s, not to %s", serverAddress, address)
				}
				return dialer.DialContext(ctx, network, address)
			},
		},
	}

	client, err := storage.NewClient(context.Background(),
		option.WithHTTPClient(httpClient),
		option.WithEndpoint(server.URL()+"/storage/v1/"),
		option.WithoutAuthentication(),
	)
	if err != nil {
		panic(err)
	}
	return client
}

// UpdateFakeServer simulates an index update by stopping the given fake
// server and returning a new one that contains the previous server's objects
// plus the new revision's objects, together with a storage client configured
// to use the new server.
//
// It doesn't add the new revision's objects to the running server via
// Server.CreateObject because fake-gcs-server's internal toBackendObjects
// converter (used on that path) strips Md5Hash before handing off to the
// backend, which then recomputes it from scratch — a path that panics under
// strict FIPS 140-3 enforcement (GODEBUG=fips140=only) since MD5 isn't an
// approved algorithm. InitialObjects bypass that recomputation (see
// PrepareFakeServer), so restarting the server keeps all object creation on
// that path instead.
//
// New revision objects are appended after the existing ones so they win any
// name conflicts (e.g. the cursor object is overwritten with the new revision).
func UpdateFakeServer(tb testing.TB, server *fakestorage.Server, revision, indexPath string) (*fakestorage.Server, *storage.Client) {
	indexContent, err := os.ReadFile(indexPath)
	require.NoError(tb, err, "index file must be populated")

	newObjects, numPackages, err := PrepareServerObjects(revision, indexContent)
	require.NoError(tb, err, "failed to prepare server objects")
	tb.Logf("Prepared %d packages with total %d server objects.", numPackages, len(newObjects))

	// Collect all existing objects from the running server so the new server
	// is additive: previous revision files remain accessible alongside the
	// new ones. GetObject round-trips through fromBackendObjects which
	// preserves the stored Md5Hash, keeping subsequent InitialObjects
	// insertion FIPS-safe (non-empty Md5Hash skips recomputation).
	var existingAttrs []fakestorage.ObjectAttrs
	var pageToken string
	for {
		listResp, err := server.ListObjectsWithOptionsPaginated(FakePackageStorageBucketInternal, fakestorage.ListOptions{PageToken: pageToken})
		require.NoError(tb, err, "failed to list existing server objects")
		existingAttrs = append(existingAttrs, listResp.Objects...)
		if listResp.NextPageToken == "" {
			break
		}
		pageToken = listResp.NextPageToken
	}
	allObjects := make([]fakestorage.Object, 0, len(existingAttrs)+len(newObjects))
	for _, attrs := range existingAttrs {
		obj, err := server.GetObject(FakePackageStorageBucketInternal, attrs.Name)
		require.NoError(tb, err, "failed to retrieve existing server object %q", attrs.Name)
		allObjects = append(allObjects, obj)
	}
	allObjects = append(allObjects, newObjects...)

	server.Stop()
	newServer := NewFakeServer(tb, allObjects)
	return newServer, ClientNoAuth(newServer)
}

type searchIndexAll struct {
	Packages []packageIndex `json:"packages"`
}

func PrepareServerObjects(revision string, indexContent []byte) ([]fakestorage.Object, int, error) {
	var index searchIndexAll
	err := json.Unmarshal(indexContent, &index)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to unmarshal index content: %w", err)
	}
	if len(index.Packages) == 0 {
		return nil, 0, fmt.Errorf("index file must contain some package entries")
	}

	var serverObjects []fakestorage.Object
	// Add cursor and index file
	serverObjects = append(serverObjects, fakestorage.Object{
		ObjectAttrs: fakestorage.ObjectAttrs{
			BucketName: FakePackageStorageBucketInternal, Name: cursorStoragePath, Md5Hash: fakeObjectMD5Hash,
		},
		Content: []byte(`{"current":"` + revision + `"}`),
	})
	serverObjects = append(serverObjects, fakestorage.Object{
		ObjectAttrs: fakestorage.ObjectAttrs{
			BucketName: FakePackageStorageBucketInternal, Name: joinObjectPaths(v2MetadataStoragePath, revision, searchIndexAllFile), Md5Hash: fakeObjectMD5Hash,
		},
		Content: indexContent,
	})
	return serverObjects, len(index.Packages), nil
}

// prepareDeltaServerObjects creates GCS objects for a delta file revision:
// a cursor.json pointing to revision and a search-index-delta.json at that revision's path.
func prepareDeltaServerObjects(revision string, deltaContent []byte) []fakestorage.Object {
	return []fakestorage.Object{
		{
			ObjectAttrs: fakestorage.ObjectAttrs{
				BucketName: FakePackageStorageBucketInternal, Name: cursorStoragePath, Md5Hash: fakeObjectMD5Hash,
			},
			Content: []byte(`{"current":"` + revision + `"}`),
		},
		{
			ObjectAttrs: fakestorage.ObjectAttrs{
				BucketName: FakePackageStorageBucketInternal, Name: joinObjectPaths(v2MetadataStoragePath, revision, searchIndexDeltaFile), Md5Hash: fakeObjectMD5Hash,
			},
			Content: deltaContent,
		},
	}
}

// UpdateFakeServerWithDelta simulates a delta update by stopping the given fake
// server and returning a new one with the previous objects plus the new revision's
// delta file (no search-index-all.json for the new revision).
func UpdateFakeServerWithDelta(tb testing.TB, server *fakestorage.Server, revision string, deltaContent []byte) (*fakestorage.Server, *storage.Client) {
	newObjects := prepareDeltaServerObjects(revision, deltaContent)

	var existingAttrs []fakestorage.ObjectAttrs
	var pageToken string
	for {
		listResp, err := server.ListObjectsWithOptionsPaginated(FakePackageStorageBucketInternal, fakestorage.ListOptions{PageToken: pageToken})
		require.NoError(tb, err, "failed to list existing server objects")
		existingAttrs = append(existingAttrs, listResp.Objects...)
		if listResp.NextPageToken == "" {
			break
		}
		pageToken = listResp.NextPageToken
	}
	allObjects := make([]fakestorage.Object, 0, len(existingAttrs)+len(newObjects))
	for _, attrs := range existingAttrs {
		obj, err := server.GetObject(FakePackageStorageBucketInternal, attrs.Name)
		require.NoError(tb, err, "failed to retrieve existing server object %q", attrs.Name)
		allObjects = append(allObjects, obj)
	}
	allObjects = append(allObjects, newObjects...)

	server.Stop()
	newServer := NewFakeServer(tb, allObjects)
	return newServer, ClientNoAuth(newServer)
}
