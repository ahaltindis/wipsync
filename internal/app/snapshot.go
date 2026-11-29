package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/ahaltindis/wipsync/internal/db"
	"github.com/ahaltindis/wipsync/internal/fingerprint"
	"github.com/ahaltindis/wipsync/internal/restic"
)

// Snapshot saves the folder's current state, unless nothing changed since
// its last snapshot; the result then has no snapshot ID. It keeps the
// folder's base and fingerprint up to date.
func (a *App) Snapshot(ctx context.Context, f db.Folder) (restic.BackupResult, error) {
	unlock, err := a.lock(f)
	if err != nil {
		return restic.BackupResult{}, err
	}
	defer unlock()
	return a.snapshot(ctx, f)
}

// snapshot is Snapshot for a caller that holds the folder's lock.
func (a *App) snapshot(ctx context.Context, f db.Folder) (restic.BackupResult, error) {
	base, err := a.DB.Base(f.Root, f.Path)
	if err != nil {
		return restic.BackupResult{}, err
	}

	// The fingerprint answers "did anything change?" without restic, which
	// would save a snapshot for as little as a directory's new timestamp.
	// If it cannot be taken, restic decides.
	print, printErr := fingerprint.Of(ctx, a.Data.Dir(f), f.Ignore)
	if printErr == nil && base != "" {
		last, err := a.DB.Fingerprint(f.Root, f.Path)
		if err != nil {
			return restic.BackupResult{}, err
		}
		if print == last {
			return restic.BackupResult{}, nil
		}
	}

	client, err := a.Client()
	if err != nil {
		return restic.BackupResult{}, err
	}
	if err := restic.CheckVersion(ctx); err != nil {
		return restic.BackupResult{}, err
	}
	if base == "" {
		// The folder's first snapshot here. If it was removed from wipsync
		// before, it is added again, as a new folder.
		pointers, err := a.Pointers()
		if err != nil {
			return restic.BackupResult{}, err
		}
		if err := pointers.Revive(ctx, f.Root, f.Path); err != nil {
			return restic.BackupResult{}, err
		}
	}
	afterPull, err := a.DB.AfterPull(f.Root, f.Path)
	if err != nil {
		return restic.BackupResult{}, err
	}
	res, err := client.Backup(ctx, restic.BackupOptions{
		Dir:       a.Data.Dir(f),
		Host:      a.Data.Client,
		Tags:      Tags(f),
		Excludes:  f.Ignore,
		Parent:    base,
		AfterPull: afterPull,
	})
	if err != nil {
		if base != "" {
			if _, findErr := client.Find(ctx, base); errors.Is(findErr, restic.ErrNoSnapshot) {
				return restic.BackupResult{}, fmt.Errorf("%s: the snapshot it is based on, %s, is gone from the repository. "+
					"If the folder was removed from wipsync, wipsync remove --here stops syncing it here, and wipsync add syncs it again as a new folder; "+
					"otherwise wipsync restore --no-save puts it on a snapshot that exists", f, base[:8])
			}
		}
		return restic.BackupResult{}, err
	}
	if res.SnapshotID != "" {
		if err := a.DB.SetBase(f.Root, f.Path, res.SnapshotID); err != nil {
			return res, fmt.Errorf("snapshot %s was saved, but not recorded as the base: %w", res.SnapshotID[:8], err)
		}
		if err := a.DB.SetAfterPull(f.Root, f.Path, false); err != nil {
			return res, err
		}
	}
	// The fingerprint from before the backup: a file that changed while
	// restic ran makes the next look differ, and is picked up then.
	if printErr == nil {
		if err := a.DB.SetFingerprint(f.Root, f.Path, print); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Changed reports whether the folder differs from its last snapshot or pull.
func (a *App) Changed(ctx context.Context, f db.Folder) (bool, error) {
	_, changed, err := a.Look(ctx, f)
	return changed, err
}

// Look takes the folder's fingerprint, and reports whether it differs from
// the one at its last snapshot or pull.
func (a *App) Look(ctx context.Context, f db.Folder) (print string, changed bool, err error) {
	last, err := a.DB.Fingerprint(f.Root, f.Path)
	if err != nil {
		return "", false, err
	}
	print, err = fingerprint.Of(ctx, a.Data.Dir(f), f.Ignore)
	return print, last == "" || print != last, err
}
