package memsync

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

const proj = "-Users-alice-work"

// machine is one computer: its own ~/.claude/projects and state, and the
// shared directory common to all machines in a test.
type machine struct {
	t *testing.T
	o *Options
}

func newMachine(t *testing.T, shared, host string) *machine {
	t.Helper()
	root := t.TempDir()
	o := &Options{
		ProjectsDir: filepath.Join(root, "projects"),
		SharedDir:   shared,
		StateDir:    filepath.Join(root, "state"),
		BackupDir:   filepath.Join(root, "backup"),
		Host:        host,
		Now:         time.Now,
	}
	if err := os.MkdirAll(filepath.Join(o.ProjectsDir, proj, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &machine{t: t, o: o}
}

func (m *machine) dir() string { return m.o.localDir(proj) }

func (m *machine) write(name, content string) {
	m.t.Helper()
	if err := os.WriteFile(filepath.Join(m.dir(), name), []byte(content), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) remove(name string) {
	m.t.Helper()
	if err := os.Remove(filepath.Join(m.dir(), name)); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) read(name string) string {
	m.t.Helper()
	data, err := os.ReadFile(filepath.Join(m.dir(), name))
	if err != nil {
		m.t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

func (m *machine) files() []string {
	m.t.Helper()
	names, err := listFiles(m.dir())
	if err != nil {
		m.t.Fatal(err)
	}
	return names
}

func (m *machine) sync() []Result {
	m.t.Helper()
	rs, err := m.o.SyncAll(false)
	if err != nil {
		m.t.Fatal(err)
	}
	return rs
}

func sharedDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "shared")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestFirstSyncMergesBothMachines(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	b := newMachine(t, shared, "host-b")

	a.write("only-a.md", "a\n")
	a.write("same.md", "same\n")
	a.write("differ.md", "from a\n")
	a.write(IndexName, "- [Only A](only-a.md)\n- [Same](same.md)\n")

	b.write("only-b.md", "b\n")
	b.write("same.md", "same\n")
	b.write("differ.md", "from b\n")
	b.write(IndexName, "- [Same](same.md)\n- [Only B](only-b.md)\n")

	a.sync()
	b.sync()
	a.sync()

	want := []string{IndexName, "differ.conflict-host-b.md", "differ.md", "only-a.md", "only-b.md", "same.md"}
	for _, m := range []*machine{a, b} {
		if got := m.files(); !reflect.DeepEqual(got, want) {
			t.Errorf("files = %v, want %v", got, want)
		}
		if got := m.read("differ.md"); got != "from a\n" {
			t.Errorf("differ.md = %q, want the shared (first) version", got)
		}
		if got := m.read("differ.conflict-host-b.md"); got != "from b\n" {
			t.Errorf("conflict file = %q", got)
		}
		wantIndex := "- [Only A](only-a.md)\n- [Same](same.md)\n- [Only B](only-b.md)\n"
		if got := m.read(IndexName); got != wantIndex {
			t.Errorf("index = %q, want %q", got, wantIndex)
		}
	}

	// A backup is taken before the first sync of a non-empty directory.
	backups, _ := filepath.Glob(filepath.Join(b.o.BackupDir, "*", proj, "differ.md"))
	if len(backups) != 1 {
		t.Errorf("backup of b = %v", backups)
	}
}

func TestChangesAndDeletionsPropagate(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	b := newMachine(t, shared, "host-b")
	a.write("keep.md", "1\n")
	a.write("gone.md", "x\n")
	a.sync()
	b.sync()

	a.write("keep.md", "2\n")
	a.remove("gone.md")
	a.write("new.md", "n\n")
	a.sync()
	b.sync()

	if got := b.files(); !reflect.DeepEqual(got, []string{"keep.md", "new.md"}) {
		t.Errorf("b files = %v", got)
	}
	if got := b.read("keep.md"); got != "2\n" {
		t.Errorf("keep.md = %q", got)
	}
}

func TestConflictAfterBothChanged(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	b := newMachine(t, shared, "host-b")
	a.write("note.md", "base\n")
	a.sync()
	b.sync()

	a.write("note.md", "edited on a\n")
	b.write("note.md", "edited on b\n")
	a.sync()
	rs := b.sync()

	if got := b.read("note.md"); got != "edited on a\n" {
		t.Errorf("note.md = %q", got)
	}
	if got := b.read("note.conflict-host-b.md"); got != "edited on b\n" {
		t.Errorf("conflict = %q", got)
	}
	if len(rs) != 1 || !reflect.DeepEqual(rs[0].Conflicts, []string{"note.conflict-host-b.md"}) {
		t.Errorf("results = %+v", rs)
	}

	// Resolving it on b (merge, delete the conflict file) propagates to a.
	b.write("note.md", "merged\n")
	b.remove("note.conflict-host-b.md")
	b.sync()
	a.sync()
	if got := a.files(); !reflect.DeepEqual(got, []string{"note.md"}) {
		t.Errorf("a files = %v", got)
	}
	if got := a.read("note.md"); got != "merged\n" {
		t.Errorf("a note.md = %q", got)
	}
}

func TestChangeWinsOverDeletion(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	b := newMachine(t, shared, "host-b")
	a.write("note.md", "base\n")
	a.sync()
	b.sync()

	a.remove("note.md")
	a.write("other.md", "o\n") // keep a's directory non-empty
	b.write("note.md", "changed\n")
	a.sync()
	b.sync()
	a.sync()

	if got := a.read("note.md"); got != "changed\n" {
		t.Errorf("a note.md = %q", got)
	}
}

func TestMissingSharedDirectoryDeletesNothing(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	a.write("note.md", "x\n")
	a.sync()

	if err := os.RemoveAll(filepath.Join(shared, proj)); err != nil {
		t.Fatal(err)
	}
	rs := a.sync()
	if got := a.files(); !reflect.DeepEqual(got, []string{"note.md"}) {
		t.Errorf("files = %v", got)
	}
	if len(rs) != 1 || len(rs[0].Warnings) == 0 {
		t.Errorf("expected a warning, got %+v", rs)
	}
}

func TestMissingSharedRootIsAnError(t *testing.T) {
	a := newMachine(t, filepath.Join(t.TempDir(), "nowhere"), "host-a")
	if _, err := a.o.SyncAll(false); err == nil {
		t.Error("expected an error")
	}
}

func TestOnlyChangedSkipsUntouchedProjects(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	a.write("note.md", "x\n")
	a.sync()

	// A change made elsewhere is not picked up by the cheap per-turn sync...
	if err := os.WriteFile(filepath.Join(shared, proj, "remote.md"), []byte("r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.o.SyncAll(true); err != nil {
		t.Fatal(err)
	}
	if got := a.files(); !reflect.DeepEqual(got, []string{"note.md"}) {
		t.Errorf("files = %v", got)
	}
	// ...but a local change is, together with the remote one.
	a.write("local.md", "l\n")
	if _, err := a.o.SyncAll(true); err != nil {
		t.Fatal(err)
	}
	if got := a.files(); !reflect.DeepEqual(got, []string{"local.md", "note.md", "remote.md"}) {
		t.Errorf("files = %v", got)
	}
}

func TestEmptyProjectIsNotShared(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	a.sync()
	if _, err := os.Stat(filepath.Join(shared, proj)); !os.IsNotExist(err) {
		t.Errorf("shared dir for an empty project was created: %v", err)
	}
}

func TestSharedProjectReachesMachineWithoutMemoryDir(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	a.write("note.md", "x\n")
	a.sync()

	b := newMachine(t, shared, "host-b")
	if err := os.RemoveAll(b.dir()); err != nil { // the project exists, memory/ not yet
		t.Fatal(err)
	}
	b.sync()
	if got := b.files(); !reflect.DeepEqual(got, []string{"note.md"}) {
		t.Errorf("files = %v", got)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	a.write("note.md", "x\n")
	a.o.DryRun = true
	rs := a.sync()
	if len(rs) != 1 || !reflect.DeepEqual(rs[0].Actions, []string{"push note.md"}) {
		t.Errorf("results = %+v", rs)
	}
	entries, _ := os.ReadDir(shared)
	if len(entries) != 0 {
		t.Errorf("shared dir touched: %v", entries)
	}
}

func TestPreservesModificationTime(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	b := newMachine(t, shared, "host-b")
	a.write("note.md", "x\n")
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(a.dir(), "note.md"), old, old); err != nil {
		t.Fatal(err)
	}
	a.sync()
	b.sync()
	fi, err := os.Stat(filepath.Join(b.dir(), "note.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !fi.ModTime().Equal(old) {
		t.Errorf("mtime = %v, want %v", fi.ModTime(), old)
	}
}

func TestMergeIndex(t *testing.T) {
	a := []byte("# Index\n\n- [One](one.md)\n")
	b := []byte("# Index\n\n- [Two](two.md)\n- [One](one.md)  \n")
	got := string(MergeIndex(a, b))
	want := "# Index\n\n- [One](one.md)\n- [Two](two.md)\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestConflictsListsLeftovers(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"note.md":                 "",
		"note.conflict-host-b.md": "",
		"other 2.md":              "",
		"v2.md":                   "",
		IndexName:                 "- [Note](note.md) — a\n- [Note](note.md) — b\n- [V2](v2.md)\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := Conflicts(dir)
	sort.Strings(got)
	want := []string{IndexName + " (duplicate entries for note.md)", "note.conflict-host-b.md", "other 2.md"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestHookRunReportsConflictsOfOwnProject(t *testing.T) {
	shared := sharedDir(t)
	a := newMachine(t, shared, "host-a")
	b := newMachine(t, shared, "host-b")
	a.write("note.md", "a\n")
	b.write("note.md", "b\n")
	a.sync()

	transcript := filepath.Join(b.o.ProjectsDir, proj, "session.jsonl")
	var out, errOut bytes.Buffer
	HookRun(b.o, "SessionStart", transcript, &out, &errOut)

	var payload struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("output %q: %v", out.String(), err)
	}
	if payload.HookSpecificOutput.HookEventName != "SessionStart" ||
		!strings.Contains(payload.HookSpecificOutput.AdditionalContext, "note.conflict-host-b.md") {
		t.Errorf("payload = %+v", payload)
	}

	// Another project's session hears nothing.
	out.Reset()
	other := filepath.Join(b.o.ProjectsDir, "-Users-alice-other", "session.jsonl")
	HookRun(b.o, "SessionStart", other, &out, &errOut)
	if out.Len() != 0 {
		t.Errorf("unexpected output %q", out.String())
	}

	// Stop never prints anything.
	out.Reset()
	HookRun(b.o, "Stop", transcript, &out, &errOut)
	if out.Len() != 0 {
		t.Errorf("unexpected output %q", out.String())
	}
}

func TestHookRunWarnsAboutLargeIndex(t *testing.T) {
	context := func(index string) string {
		t.Helper()
		m := newMachine(t, sharedDir(t), "host-a")
		m.write(IndexName, index)
		transcript := filepath.Join(m.o.ProjectsDir, proj, "session.jsonl")
		var out, errOut bytes.Buffer
		HookRun(m.o, "SessionStart", transcript, &out, &errOut)
		if out.Len() == 0 {
			return ""
		}
		var payload struct {
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("output %q: %v", out.String(), err)
		}
		return payload.HookSpecificOutput.AdditionalContext
	}
	entries := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "- [n%d](n%d.md) — x\n", i, i)
		}
		return b.String()
	}
	if got := context(entries(159)); got != "" {
		t.Errorf("159 lines: unexpected warning %q", got)
	}
	if got := context(entries(160)); !strings.Contains(got, "160 行") {
		t.Errorf("160 lines: got %q", got)
	}
	// 100 lines: few, but the characters (newlines included) pass 80% of the size.
	if got := context(strings.Repeat(strings.Repeat("あ", 200)+"\n", 100)); !strings.Contains(got, "20099 文字") {
		t.Errorf("20099 characters: got %q", got)
	}
	if got := context(strings.Repeat(strings.Repeat("あ", 199)+"\n", 100)); got != "" {
		t.Errorf("19999 characters: unexpected warning %q", got)
	}
}
