// Package memsync keeps Claude Code's auto-memory in step across machines.
//
// Claude Code writes its auto-memory under ~/.claude/projects/<project>/memory/,
// which never leaves the machine. memsync mirrors every such directory into a
// shared directory (typically one synced by iCloud Drive) and back again, so a
// memory written on one machine is read by Claude Code on the others.
//
// The memory directories themselves stay ordinary local directories. Turning
// them into symlinks to the shared location does not work: Claude Code resolves
// the link, sees the write landing outside the memory directory and refuses it,
// even when the target is allowed in permissions or added as a directory.
//
// Each project is synced three ways: the local directory, the shared directory,
// and the state both had after the previous sync (the base, kept per machine).
// A file changed on one side only is copied to the other, deletions included.
// A file changed differently on both sides is a conflict: the shared version
// keeps the name, and the local version is kept next to it as
// <stem>.conflict-<host>.md for Claude to merge by hand. MEMORY.md, the index,
// is merged line by line instead.
//
// The first sync of a project has no base, so it behaves as a plain merge:
// files present on one side are copied over, and files that differ become
// conflicts. Nothing is ever deleted on a first sync.
package memsync

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// IndexName is the memory index Claude Code loads at the start of a session.
const IndexName = "MEMORY.md"

// Options says where the directories are. Use FromEnv for the real ones.
type Options struct {
	ProjectsDir string // ~/.claude/projects
	SharedDir   string // the directory shared between machines
	StateDir    string // per-machine record of the last sync
	BackupDir   string // copies of local memory taken before a first sync
	Host        string // used in the names of conflict files
	DryRun      bool   // report what would happen without touching anything
	Now         func() time.Time
}

// Result is what a sync did to one project.
type Result struct {
	Project   string
	Actions   []string // human-readable log of what was done (or would be)
	Conflicts []string // unresolved conflict files in the local memory directory
	Warnings  []string
}

// fileState is what the base remembers about one file.
type fileState struct {
	Hash  string `json:"hash"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // of the local copy, in nanoseconds
}

type state struct {
	Files map[string]fileState `json:"files"`
}

type entry struct {
	hash  string
	size  int64
	mtime time.Time
}

// SyncAll syncs every project that has auto-memory on this machine or in the
// shared directory. With onlyChanged it skips projects whose local memory is
// unchanged since the last sync, without reading the shared directory at all;
// that keeps the per-turn hook cheap.
func (o *Options) SyncAll(onlyChanged bool) ([]Result, error) {
	if fi, err := os.Stat(o.SharedDir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("shared memory directory is not available: %s", o.SharedDir)
	}
	if err := os.MkdirAll(o.StateDir, 0o755); err != nil {
		return nil, err
	}
	unlock, err := lock(filepath.Join(o.StateDir, ".lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()

	projects, err := o.projects()
	if err != nil {
		return nil, err
	}
	var results []Result
	for _, p := range projects {
		if onlyChanged && !o.localChanged(p) {
			continue
		}
		r := o.syncProject(p)
		if len(r.Actions) > 0 || len(r.Conflicts) > 0 || len(r.Warnings) > 0 {
			results = append(results, r)
		}
	}
	return results, nil
}

// projects lists the candidates: every local project with a memory directory,
// plus every shared project that this machine has used too.
func (o *Options) projects() ([]string, error) {
	seen := map[string]bool{}
	entries, err := os.ReadDir(o.ProjectsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(o.ProjectsDir, e.Name(), "memory")); err == nil && fi.IsDir() {
			seen[e.Name()] = true
		}
	}
	shared, err := os.ReadDir(o.SharedDir)
	if err != nil {
		return nil, err
	}
	for _, e := range shared {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if fi, err := os.Stat(filepath.Join(o.ProjectsDir, e.Name())); err == nil && fi.IsDir() {
			seen[e.Name()] = true
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

func (o *Options) localDir(p string) string  { return filepath.Join(o.ProjectsDir, p, "memory") }
func (o *Options) sharedDir(p string) string { return filepath.Join(o.SharedDir, p) }
func (o *Options) statePath(p string) string { return filepath.Join(o.StateDir, p+".json") }

// localChanged reports whether the local memory differs from the base, judged
// by names, sizes and modification times only.
func (o *Options) localChanged(p string) bool {
	base, ok := o.loadState(p)
	names, err := listFiles(o.localDir(p))
	if err != nil {
		return false
	}
	if !ok {
		return len(names) > 0
	}
	if len(names) != len(base.Files) {
		return true
	}
	for _, n := range names {
		b, ok := base.Files[n]
		if !ok {
			return true
		}
		fi, err := os.Stat(filepath.Join(o.localDir(p), n))
		if err != nil || fi.Size() != b.Size || fi.ModTime().UnixNano() != b.MTime {
			return true
		}
	}
	return false
}

func (o *Options) syncProject(p string) (r Result) {
	r.Project = p
	local, shared := o.localDir(p), o.sharedDir(p)
	base, hasBase := o.loadState(p)

	localNames, err := listFiles(local)
	if err != nil {
		r.Warnings = append(r.Warnings, err.Error())
		return r
	}
	_, sharedErr := os.Stat(shared)
	sharedExists := sharedErr == nil

	if !hasBase {
		if len(localNames) == 0 && !sharedExists {
			return r // nothing to share yet; do not litter the shared directory
		}
		if len(localNames) > 0 && !o.DryRun {
			if dst, err := o.backup(p, local); err != nil {
				r.Warnings = append(r.Warnings, "backup failed, skipped: "+err.Error())
				return r
			} else {
				r.Actions = append(r.Actions, "backed up local memory to "+dst)
			}
		}
	}

	// Guards against a missing or emptied side being read as "everything was
	// deleted" and propagated.
	if hasBase && len(base.Files) > 0 {
		if !sharedExists {
			r.Warnings = append(r.Warnings, "shared directory is missing, skipped: "+shared)
			return r
		}
	}

	if !o.DryRun {
		if err := os.MkdirAll(shared, 0o755); err != nil {
			r.Warnings = append(r.Warnings, err.Error())
			return r
		}
		if err := os.MkdirAll(local, 0o755); err != nil {
			r.Warnings = append(r.Warnings, err.Error())
			return r
		}
	}

	L, err := scan(local)
	if err != nil {
		r.Warnings = append(r.Warnings, err.Error())
		return r
	}
	S, err := scan(shared)
	if err != nil && sharedExists {
		r.Warnings = append(r.Warnings, err.Error())
		return r
	}
	pending := placeholders(shared)

	if hasBase && len(base.Files) > 0 {
		if len(S) == 0 && len(pending) == 0 {
			r.Warnings = append(r.Warnings, "shared directory is empty, skipped: "+shared)
			return r
		}
		if len(L) == 0 {
			r.Warnings = append(r.Warnings, "local memory directory is empty, skipped: "+local)
			return r
		}
	}

	names := map[string]bool{}
	for n := range L {
		names[n] = true
	}
	for n := range S {
		names[n] = true
	}
	if hasBase {
		for n := range base.Files {
			names[n] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	do := func(desc string, f func() error) {
		r.Actions = append(r.Actions, desc)
		if o.DryRun {
			return
		}
		if err := f(); err != nil {
			r.Warnings = append(r.Warnings, desc+": "+err.Error())
		}
	}

	for _, n := range sorted {
		if pending[n] {
			// Not downloaded from iCloud yet; we cannot tell what it holds.
			continue
		}
		l, s := L[n].hash, S[n].hash
		b := ""
		if hasBase {
			b = base.Files[n].Hash
		}
		lp, sp := filepath.Join(local, n), filepath.Join(shared, n)
		switch {
		case l == s:
			// already the same (or gone on both sides)
		case l == b:
			if s == "" {
				do("delete local "+n, func() error { return os.Remove(lp) })
			} else {
				do("pull "+n, func() error { return copyFile(sp, lp) })
			}
		case s == b:
			if l == "" {
				do("delete shared "+n, func() error { return os.Remove(sp) })
			} else {
				do("push "+n, func() error { return copyFile(lp, sp) })
			}
		case l == "":
			// deleted here, changed there: keep the change
			do("pull "+n+" (deleted locally, changed elsewhere)", func() error { return copyFile(sp, lp) })
		case s == "":
			do("push "+n+" (deleted elsewhere, changed locally)", func() error { return copyFile(lp, sp) })
		case n == IndexName:
			do("merge "+n, func() error { return mergeIndexFiles(lp, sp) })
		default:
			cname := o.conflictName(n, L, S)
			do("conflict "+n+" -> "+cname, func() error {
				if err := copyFile(lp, filepath.Join(shared, cname)); err != nil {
					return err
				}
				if err := copyFile(lp, filepath.Join(local, cname)); err != nil {
					return err
				}
				return copyFile(sp, lp)
			})
		}
	}

	if !o.DryRun {
		after, err := scan(local)
		if err != nil {
			r.Warnings = append(r.Warnings, err.Error())
		} else {
			st := state{Files: map[string]fileState{}}
			for n, e := range after {
				if pending[n] {
					// Left untouched this round; remember what we knew before.
					if old, ok := base.Files[n]; ok {
						st.Files[n] = old
					}
					continue
				}
				st.Files[n] = fileState{Hash: e.hash, Size: e.size, MTime: e.mtime.UnixNano()}
			}
			if err := o.saveState(p, st); err != nil {
				r.Warnings = append(r.Warnings, err.Error())
			}
		}
	}
	r.Conflicts = Conflicts(local)
	return r
}

var unsafeHost = regexp.MustCompile(`[^A-Za-z0-9-]+`)

func (o *Options) conflictName(n string, L, S map[string]entry) string {
	stem := strings.TrimSuffix(n, filepath.Ext(n))
	host := unsafeHost.ReplaceAllString(o.Host, "-")
	if host == "" {
		host = "unknown"
	}
	for i := 1; ; i++ {
		c := fmt.Sprintf("%s.conflict-%s%s", stem, host, filepath.Ext(n))
		if i > 1 {
			c = fmt.Sprintf("%s.conflict-%s-%d%s", stem, host, i, filepath.Ext(n))
		}
		if _, ok := L[c]; ok {
			continue
		}
		if _, ok := S[c]; ok {
			continue
		}
		return c
	}
}

var (
	conflictFile = regexp.MustCompile(`\.conflict-[A-Za-z0-9-]+\.md$`)
	icloudCopy   = regexp.MustCompile(` [0-9]+\.md$`) // "note 2.md", made by iCloud on a clash
	indexLink    = regexp.MustCompile(`\]\(([^)]+)\)`)
)

// Conflicts lists what is left for a human (or Claude) to merge in a local
// memory directory: conflict files, iCloud's duplicate copies, and index
// entries pointing at the same file more than once.
func Conflicts(dir string) []string {
	names, err := listFiles(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		if conflictFile.MatchString(n) || icloudCopy.MatchString(n) {
			out = append(out, n)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, IndexName)); err == nil {
		count := map[string]int{}
		for _, m := range indexLink.FindAllSubmatch(data, -1) {
			count[string(m[1])]++
		}
		var dups []string
		for link, c := range count {
			if c > 1 {
				dups = append(dups, link)
			}
		}
		sort.Strings(dups)
		for _, d := range dups {
			out = append(out, IndexName+" (duplicate entries for "+d+")")
		}
	}
	return out
}

// mergeIndexFiles writes the line-wise union of both indexes to both places:
// the shared lines in their order, then local lines the shared one lacks.
func mergeIndexFiles(localPath, sharedPath string) error {
	l, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	s, err := os.ReadFile(sharedPath)
	if err != nil {
		return err
	}
	merged := MergeIndex(s, l)
	if err := writeAtomic(sharedPath, merged, time.Now()); err != nil {
		return err
	}
	return copyFile(sharedPath, localPath)
}

// MergeIndex returns the lines of a followed by the lines of b that a does not
// already contain (ignoring trailing white space). Blank lines in b are dropped.
func MergeIndex(a, b []byte) []byte {
	have := map[string]bool{}
	var buf bytes.Buffer
	for _, line := range splitLines(a) {
		have[strings.TrimRight(line, " \t")] = true
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	for _, line := range splitLines(b) {
		key := strings.TrimRight(line, " \t")
		if key == "" || have[key] {
			continue
		}
		have[key] = true
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func splitLines(data []byte) []string {
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

// listFiles returns the regular, non-hidden files directly in dir. A missing
// directory is empty.
func listFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !e.Type().IsRegular() {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out, nil
}

func scan(dir string) (map[string]entry, error) {
	names, err := listFiles(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]entry{}
	for _, n := range names {
		p := filepath.Join(dir, n)
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		out[n] = entry{hash: hex.EncodeToString(sum[:]), size: fi.Size(), mtime: fi.ModTime()}
	}
	return out, nil
}

// placeholders returns the names iCloud has not downloaded yet, which older
// macOS shows as ".<name>.icloud".
func placeholders(dir string) map[string]bool {
	out := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".icloud") {
			out[strings.TrimSuffix(strings.TrimPrefix(n, "."), ".icloud")] = true
		}
	}
	return out
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	return writeAtomic(dst, data, fi.ModTime())
}

// writeAtomic replaces dst in one rename, keeping the given modification time
// so that "when was this memory written" survives the trip between machines.
func writeAtomic(dst string, data []byte, mtime time.Time) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".memsync-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return err
	}
	if err := os.Chtimes(name, mtime, mtime); err != nil {
		return err
	}
	return os.Rename(name, dst)
}

func (o *Options) backup(p, local string) (string, error) {
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	dst := filepath.Join(o.BackupDir, now().Format("20060102-150405"), p)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", err
	}
	names, err := listFiles(local)
	if err != nil {
		return "", err
	}
	for _, n := range names {
		if err := copyFile(filepath.Join(local, n), filepath.Join(dst, n)); err != nil {
			return "", err
		}
	}
	return dst, nil
}

func (o *Options) loadState(p string) (state, bool) {
	data, err := os.ReadFile(o.statePath(p))
	if err != nil {
		return state{}, false
	}
	var st state
	if err := json.Unmarshal(data, &st); err != nil || st.Files == nil {
		return state{}, false
	}
	return st, true
}

func (o *Options) saveState(p string, st state) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(o.statePath(p), data, time.Now())
}

func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
