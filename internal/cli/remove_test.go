package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// A folder removed on one client is gone from the repository, and the
// other client drops it when it next looks, keeping its files.
func TestRemoveEverywhere(t *testing.T) {
	a := newEnv(t)
	repo := a.repo()
	const name = "Projects/app"
	a.write("Projects/app/main.py", "print(1)\n")
	dirA := filepath.Join(a.home, "Projects/app")
	a.must("\n", "add", dirA)
	a.must("", "snapshot", dirA)
	a.must("", "push", dirA)

	b := a.secondClient("client-b")
	b.must("\n", "pull", name)
	b.write("Projects/app/main.py", "print(2)\n")
	dirB := filepath.Join(b.home, "Projects/app")
	b.must("", "snapshot", dirB)

	// Saying no changes nothing.
	a.use()
	out := a.must("n\n", "remove", dirA)
	for _, want := range []string{
		"Remove " + name + " from wipsync, on every client?",
		"2 snapshots, from client-a, client-b",
		"master ",
		"client-b has work newer than master: ",
		"No files are deleted",
		"nothing removed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("remove answered no: missing %q in\n%s", want, out)
		}
	}
	if n := len(a.snapshots(repo)); n != 2 {
		t.Fatalf("%d snapshots after saying no, want 2", n)
	}

	out = a.must("y\n", "remove", dirA)
	if !strings.Contains(out, "removed "+name+" from wipsync: deleted 2 snapshots") ||
		!strings.Contains(out, "its files in "+dirA+" are untouched") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if n := len(a.snapshots(repo)); n != 0 {
		t.Errorf("%d snapshots left in the repository", n)
	}
	if got := a.read("Projects/app/main.py"); got != "print(1)\n" {
		t.Errorf("the remover's file = %q", got)
	}
	if f := a.data().Folders; len(f) != 0 {
		t.Errorf("the remover still has %v", f)
	}
	if out := a.must("", "list"); strings.Contains(out, name) {
		t.Errorf("list on the remover shows it:\n%s", out)
	}

	// The other client cannot push it, and drops it when it lists.
	if _, err := b.run("", "push", dirB); err == nil {
		t.Error("push of a removed folder succeeded")
	}
	out = b.must("", "list")
	if !strings.Contains(out, name+" was removed from wipsync by client-a and is no longer synced here; its files in "+dirB+" are untouched") {
		t.Errorf("list on the other client:\n%s", out)
	}
	if f := b.data().Folders; len(f) != 0 {
		t.Errorf("the other client still has %v", f)
	}
	if got := b.read("Projects/app/main.py"); got != "print(2)\n" {
		t.Errorf("the other client's file = %q", got)
	}
	if out := b.must("", "list"); strings.Contains(out, name) {
		t.Errorf("told twice, or still listed:\n%s", out)
	}

	// Added again, it is a new folder that the other client sees.
	a.use()
	a.must("\n", "add", dirA)
	a.must("", "snapshot", dirA)
	a.must("", "push", dirA)
	if out := b.must("", "list"); !strings.Contains(out, name+"\n") || !strings.Contains(out, "not on this client yet") {
		t.Errorf("after adding it again:\n%s", out)
	}
}

// A folder that is not on this client can be removed by its name.
func TestRemoveNotHere(t *testing.T) {
	a := newEnv(t)
	repo := a.repo()
	a.write("Projects/app/main.py", "print(1)\n")
	dirA := filepath.Join(a.home, "Projects/app")
	a.must("\n", "add", dirA)
	a.must("", "snapshot", dirA)

	b := a.secondClient("client-b")
	if out := b.must("", "remove", "--yes", "Projects/app"); !strings.Contains(out, "deleted 1 snapshot;") || strings.Contains(out, "untouched") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if n := len(a.snapshots(repo)); n != 0 {
		t.Errorf("%d snapshots left", n)
	}
	if _, err := b.run("", "remove", "--yes", "Projects/nothing"); err == nil || !strings.Contains(err.Error(), "there is no folder Projects/nothing") {
		t.Errorf("remove of an unknown folder: %v", err)
	}

	// The client that has it drops it when it next looks.
	a.must("", "list")
	if f := a.data().Folders; len(f) != 0 {
		t.Errorf("not dropped: %v", f)
	}
}

// --here stops syncing on this client only.
func TestRemoveHere(t *testing.T) {
	a := newEnv(t)
	repo := a.repo()
	a.write("Projects/app/main.py", "print(1)\n")
	dirA := filepath.Join(a.home, "Projects/app")
	a.must("\n", "add", dirA)
	a.must("", "snapshot", dirA)
	a.must("", "push", dirA)

	out := a.must("", "remove", "--here", dirA)
	if !strings.Contains(out, "Projects/app is no longer synced on this client; its files in "+dirA+" are untouched") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if n := len(a.snapshots(repo)); n != 1 {
		t.Errorf("%d snapshots, want the 1 kept", n)
	}
	if out := a.must("", "list"); !strings.HasPrefix(out, "Projects/app\n") || strings.Contains(out, dirA) {
		t.Errorf("list after --here, want it as not on this client:\n%s", out)
	}
	if _, err := a.run("", "remove", "--here", "Projects/app"); err == nil {
		t.Error("--here of a folder not on this client succeeded")
	}
}
