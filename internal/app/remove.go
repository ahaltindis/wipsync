package app

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ahaltindis/wipsync/internal/db"
	"github.com/ahaltindis/wipsync/internal/restic"
)

// RemovePlan is what removing a folder everywhere would delete, for the
// question asked first.
type RemovePlan struct {
	Folder    db.Folder
	Dir       string            // where it is on this client; "" if it is not
	Snapshots []restic.Snapshot // from all clients, newest first
	Master    string            // "" if it has none
	Clients   []string          // that have snapshots of it, sorted

	// Newer is each client's latest snapshot that master does not contain:
	// work that is in no master, and goes with the history.
	Newer []restic.Snapshot
}

// Lines describe the plan for the question asked before removing.
func (p RemovePlan) Lines() []string {
	var lines []string
	switch n := len(p.Snapshots); {
	case n == 0:
		lines = append(lines, "it has no snapshots")
	case n == 1:
		lines = append(lines, "1 snapshot, from "+strings.Join(p.Clients, ", "))
	default:
		lines = append(lines, fmt.Sprintf("%d snapshots, from %s", n, strings.Join(p.Clients, ", ")))
	}
	if i := slices.IndexFunc(p.Snapshots, func(s restic.Snapshot) bool { return s.ID == p.Master }); i >= 0 {
		lines = append(lines, "master "+Brief(p.Snapshots[i]))
	} else if p.Master != "" {
		lines = append(lines, "master "+p.Master[:8])
	}
	for _, s := range p.Newer {
		lines = append(lines, fmt.Sprintf("%s has work newer than master: %s", s.Host, Brief(s)))
	}
	lines = append(lines, "No files are deleted, on any client; only the history.")
	return lines
}

// Resolve finds the folder a request to remove is about: one on this
// client as Folder finds it, or any folder named as "Root/path", which may
// be on other clients only. known says it is on this client.
func (a *App) Resolve(arg string) (f db.Folder, known bool, err error) {
	f, err = a.Folder(arg)
	if err == nil {
		return f, true, nil
	}
	if _, statErr := os.Stat(arg); statErr != nil {
		if root, path, ok := SplitName(arg); ok {
			return db.Folder{Root: root, Path: path}, false, nil
		}
	}
	return db.Folder{}, false, err
}

// PlanRemove reads what removing the folder everywhere would delete. A
// folder that is neither on this client nor in the repository is an error.
func (a *App) PlanRemove(ctx context.Context, f db.Folder) (RemovePlan, error) {
	var p RemovePlan
	if a.tracked(f) {
		p.Dir = a.Data.Dir(f)
	}
	client, pointers, err := a.remote(ctx)
	if err != nil {
		return p, err
	}
	list, err := client.Snapshots(ctx, Tags(f))
	if err != nil {
		return p, err
	}
	if p.Master, err = pointers.Master(ctx, f.Root, f.Path); err != nil {
		return p, err
	}
	if len(list) == 0 && p.Master == "" && p.Dir == "" {
		return p, fmt.Errorf("there is no folder %s, on this client or in the repository; see wipsync list", f)
	}
	return newPlan(f, p.Dir, p.Master, list), nil
}

// PlanOf is the plan for a folder as a survey found it, read no further.
func PlanOf(st FolderState) RemovePlan {
	list := slices.Clone(st.Snapshots)
	slices.Reverse(list)
	return newPlan(st.Folder, st.Dir, st.Master, list)
}

// newPlan works out the plan from the folder's snapshots, oldest first.
func newPlan(f db.Folder, dir, master string, list []restic.Snapshot) RemovePlan {
	p := RemovePlan{Folder: f, Dir: dir, Master: master}
	parents := map[string]string{}
	latest := map[string]restic.Snapshot{}
	for _, s := range list {
		parents[s.ID] = s.Parent
		latest[s.Host] = s
	}
	for host, s := range latest {
		p.Clients = append(p.Clients, host)
		if s.ID != p.Master && !descends(parents, p.Master, s.ID) {
			p.Newer = append(p.Newer, s)
		}
	}
	slices.Sort(p.Clients)
	slices.SortFunc(p.Newer, func(x, y restic.Snapshot) int { return y.Time.Compare(x.Time) })
	p.Snapshots = slices.Clone(list)
	slices.Reverse(p.Snapshots)
	return p
}

// RemoveResult says what a removal did.
type RemoveResult struct {
	Forgotten int  // snapshots deleted from the repository
	Untracked bool // the folder was on this client, and is no longer synced here
}

// forgetRounds is how often Remove lists and forgets the folder's
// snapshots at most: another client may snapshot it meanwhile.
const forgetRounds = 5

// Remove removes the folder from wipsync everywhere: it marks it removed
// on the server, which drops its master and refuses pushes, deletes all
// its snapshots, and stops syncing it here. Other clients drop it when
// they next read the repository. No files are touched, here or anywhere.
func (a *App) Remove(ctx context.Context, f db.Folder) (RemoveResult, error) {
	var res RemoveResult
	unlock, err := a.lock(f)
	if err != nil {
		return res, err
	}
	defer unlock()
	client, pointers, err := a.remote(ctx)
	if err != nil {
		return res, err
	}
	// The tombstone first: from here on every client sees the folder as
	// removed, even if what follows is cut off.
	if err := pointers.Remove(ctx, f.Root, f.Path, a.Data.Client); err != nil {
		return res, err
	}
	for round := 0; ; round++ {
		list, err := client.Snapshots(ctx, Tags(f))
		if err != nil {
			return res, err
		}
		if len(list) == 0 {
			break
		}
		if round == forgetRounds {
			return res, fmt.Errorf("%s: %d snapshots are left, as another client keeps taking them; run wipsync remove again", f, len(list))
		}
		ids := make([]string, len(list))
		for i, s := range list {
			ids[i] = s.ID
		}
		if err := client.Forget(ctx, ids...); err != nil {
			return res, fmt.Errorf("%s is marked removed, but its snapshots could not all be deleted; run wipsync remove again: %w", f, err)
		}
		res.Forgotten += len(ids)
	}
	if a.tracked(f) {
		if err := a.untrack(f); err != nil {
			return res, err
		}
		res.Untracked = true
	}
	return res, nil
}

// Untrack stops syncing the folder on this client only. The repository is
// not touched, so the folder can be pulled again; its files stay.
func (a *App) Untrack(f db.Folder) error {
	if !a.tracked(f) {
		return fmt.Errorf("%s is not synced on this client", f)
	}
	unlock, err := a.lock(f)
	if err != nil {
		return err
	}
	defer unlock()
	return a.untrack(f)
}

// untrack is Untrack for a caller that holds the folder's lock.
func (a *App) untrack(f db.Folder) error {
	if err := a.DB.Update(func(w db.Writer) error { return w.RemoveFolder(f.Root, f.Path) }); err != nil {
		return err
	}
	a.Data.Folders = slices.DeleteFunc(a.Data.Folders, func(g db.Folder) bool { return g.String() == f.String() })
	return nil
}

// tracked reports whether the folder is synced on this client.
func (a *App) tracked(f db.Folder) bool {
	return slices.ContainsFunc(a.Data.Folders, func(g db.Folder) bool { return g.String() == f.String() })
}

// Dropped is a folder that another client removed from wipsync, and that
// this client stopped syncing when it saw that.
type Dropped struct {
	Folder db.Folder
	Dir    string // where its files still are
	By     string // the client that removed it; "" if not known
}

func (d Dropped) Line() string {
	by := ""
	if d.By != "" && d.By != "-" {
		by = " by " + d.By
	}
	return fmt.Sprintf("%s was removed from wipsync%s and is no longer synced here; its files in %s are untouched", d.Folder, by, d.Dir)
}

// dropRemoved stops syncing the folders here that the server marks as
// removed. removed maps a folder's name to the client that removed it. A
// folder without a base is kept: it was added here since, and its first
// snapshot clears the mark. One that is busy is left for the next look.
func (a *App) dropRemoved(removed map[string]string) ([]Dropped, error) {
	var dropped []Dropped
	for _, f := range slices.Clone(a.Data.Folders) {
		by, ok := removed[f.String()]
		if !ok {
			continue
		}
		base, err := a.DB.Base(f.Root, f.Path)
		if err != nil {
			return dropped, err
		}
		if base == "" {
			continue
		}
		unlock, err := a.lock(f)
		if err != nil {
			continue
		}
		dir := a.Data.Dir(f)
		err = a.untrack(f)
		unlock()
		if err != nil {
			return dropped, err
		}
		dropped = append(dropped, Dropped{Folder: f, Dir: dir, By: by})
	}
	return dropped, nil
}
