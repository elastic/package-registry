// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"cloud.google.com/go/storage"
	"go.elastic.co/apm/v2"
	"go.uber.org/zap"

	"github.com/elastic/package-registry/packages"
)

// packageIndexEntry mirrors the package_manifest wrapper used by package-storage-infra
// when writing added/updated entries to the delta file.
type packageIndexEntry struct {
	PackageManifest packages.Package `json:"package_manifest"`
}

// SearchIndexDelta holds the changes between two consecutive index revisions.
// Field names match the JSON produced by package-storage-infra:
//   - added/updated entries are wrapped in {"package_manifest": {...}}
//   - removed entries use the key "removed" (not "deleted")
type SearchIndexDelta struct {
	Added   []packageIndexEntry `json:"added"`
	Updated []packageIndexEntry `json:"updated"`
	Removed []removedPackageRef `json:"removed"`
}

// removedPackageRef identifies a package to remove by name and version.
type removedPackageRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func loadSearchIndexDelta(ctx context.Context, logger *zap.Logger, storageClient *storage.Client, bucketName, rootStoragePath string, aCursor cursor) (*SearchIndexDelta, error) {
	span, ctx := apm.StartSpan(ctx, "LoadSearchIndexDelta", "app")
	defer span.End()

	logger.Debug("load search-index-delta", zap.String("delta.file", searchIndexDeltaFile))

	rootedPath := buildIndexStoragePath(rootStoragePath, aCursor, searchIndexDeltaFile)
	objectReader, err := storageClient.Bucket(bucketName).Object(rootedPath).NewReader(ctx)
	if err != nil {
		return nil, fmt.Errorf("can't read the delta file (path: %s): %w", rootedPath, err)
	}
	defer objectReader.Close()

	return decodeSearchIndexDelta(json.NewDecoder(objectReader))
}

// decodeSearchIndexDelta parses a delta document, streaming each array one
// element at a time as loadSearchIndexAll does for "packages": dec.Decode of the
// whole document would keep the raw delta in memory for the entire parse.
//
// It accepts the same documents as dec.Decode(&SearchIndexDelta{}) did, and
// rejects what it rejected: an empty or truncated file must fail so the indexer
// falls back to a full sync instead of applying a partial delta.
//
// Each of the "added", "updated" and "removed" keys is expected to appear at
// most once in the document. If one is repeated, its last list replaces the
// earlier ones.
func decodeSearchIndexDelta(dec *json.Decoder) (*SearchIndexDelta, error) {
	var delta SearchIndexDelta

	token, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("unexpected error while reading delta file: %w", err)
	}
	if token == nil {
		// A literal null decodes to an empty delta.
		return &delta, nil
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("expected opening object in delta file, found %v", token)
	}

	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("unexpected error while reading delta file: %w", err)
		}
		key, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("expected object key in delta file, found %v", token)
		}
		// Keys match case-insensitively, as in encoding/json. A repeated key
		// replaces the earlier list, so each case resets its slice first.
		// encoding/json would instead decode the second array into the
		// elements of the first, field by field, but a delta file never
		// repeats a key.
		switch {
		case strings.EqualFold(key, "added"):
			delta.Added = nil
			err = streamJSONArray(dec, func() error {
				var entry packageIndexEntry
				if err := dec.Decode(&entry); err != nil {
					return fmt.Errorf("unexpected error parsing added package from delta file: %w", err)
				}
				delta.Added = append(delta.Added, entry)
				return nil
			})
		case strings.EqualFold(key, "updated"):
			delta.Updated = nil
			err = streamJSONArray(dec, func() error {
				var entry packageIndexEntry
				if err := dec.Decode(&entry); err != nil {
					return fmt.Errorf("unexpected error parsing updated package from delta file: %w", err)
				}
				delta.Updated = append(delta.Updated, entry)
				return nil
			})
		case strings.EqualFold(key, "removed"):
			delta.Removed = nil
			err = streamJSONArray(dec, func() error {
				var ref removedPackageRef
				if err := dec.Decode(&ref); err != nil {
					return fmt.Errorf("unexpected error parsing removed package from delta file: %w", err)
				}
				delta.Removed = append(delta.Removed, ref)
				return nil
			})
		default:
			// Keep the decoder aligned when the file contains a field this
			// version does not know about.
			var skipped json.RawMessage
			err = dec.Decode(&skipped)
			if err != nil {
				err = fmt.Errorf("unexpected error while skipping delta field %q: %w", key, err)
			}
		}
		if err != nil {
			return nil, err
		}
	}

	token, err = dec.Token()
	if err != nil {
		return nil, fmt.Errorf("unexpected error while reading delta file: %w", err)
	}
	if delim, ok := token.(json.Delim); !ok || delim != '}' {
		return nil, fmt.Errorf("expected closing object in delta file, found %v", token)
	}
	return &delta, nil
}

// streamJSONArray reads one JSON array from dec, which must be positioned at
// the value of an object key, and calls decodeElem for each element. A null
// value is read as an empty array.
func streamJSONArray(dec *json.Decoder, decodeElem func() error) error {
	token, err := dec.Token()
	if err != nil {
		return fmt.Errorf("unexpected error while reading delta file: %w", err)
	}
	if token == nil {
		return nil
	}
	if delim, ok := token.(json.Delim); !ok || delim != '[' {
		return fmt.Errorf("expected opening array, found %v", token)
	}
	for dec.More() {
		if err := decodeElem(); err != nil {
			return err
		}
	}
	token, err = dec.Token()
	if err != nil {
		return fmt.Errorf("unexpected error while reading delta file: %w", err)
	}
	if delim, ok := token.(json.Delim); !ok || delim != ']' {
		return fmt.Errorf("expected closing array, found %v", token)
	}
	return nil
}

// LoadSearchIndexDelta reads and parses the delta file for the given cursor value.
func LoadSearchIndexDelta(ctx context.Context, logger *zap.Logger, storageClient *storage.Client, storageBucketInternal, cursorValue string) (*SearchIndexDelta, error) {
	bucketName, rootStoragePath, err := extractBucketNameFromURL(storageBucketInternal)
	if err != nil {
		return nil, fmt.Errorf("can't extract bucket name from URL: %w", err)
	}
	return loadSearchIndexDelta(ctx, logger, storageClient, bucketName, rootStoragePath, cursor{Current: cursorValue})
}
