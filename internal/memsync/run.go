package memsync

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/delphinus/homebrew-claude-code-hooks/internal/config"
)

// EnvSharedDir names the shared directory. memsync does nothing unless it is set.
const EnvSharedDir = "CLAUDE_MEMORY_SYNC_DIR"

// FromEnv builds Options for this machine. ok is false when syncing is not
// enabled, i.e. CLAUDE_MEMORY_SYNC_DIR is unset.
func FromEnv() (o *Options, ok bool) {
	shared := os.Getenv(EnvSharedDir)
	if shared == "" {
		return nil, false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, false
	}
	if strings.HasPrefix(shared, "~/") {
		shared = filepath.Join(home, shared[2:])
	}
	projects := filepath.Join(home, ".claude", "projects")
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		projects = filepath.Join(v, "projects")
	}
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	return &Options{
		ProjectsDir: projects,
		SharedDir:   shared,
		StateDir:    filepath.Join(config.CacheDir(), "memory-sync"),
		BackupDir:   filepath.Join(home, ".local", "share", "claude-code-hooks", "memory-backup"),
		Host:        host,
		Now:         time.Now,
	}, true
}

// HookRun is the SessionStart / Stop hook. SessionStart syncs everything and,
// when the session's own project has conflicts left, hands them to Claude as
// additional context. Any other event only pushes local changes.
//
// Hook failures never block the session: problems are reported, not returned.
func HookRun(o *Options, event, transcriptPath string, stdout, stderr io.Writer) {
	start := event == "SessionStart"
	results, err := o.SyncAll(!start)
	if err != nil {
		fmt.Fprintf(stderr, "memory-sync: %v\n", err)
		if start {
			emitContext(stdout, "自動メモの端末間の同期に失敗しました: "+err.Error()+"\nユーザに伝えてください。")
		}
		return
	}
	for _, r := range results {
		for _, w := range r.Warnings {
			fmt.Fprintf(stderr, "memory-sync: %s: %s\n", r.Project, w)
		}
	}
	if !start || transcriptPath == "" {
		return
	}
	project := filepath.Base(filepath.Dir(transcriptPath))
	var conflicts, warnings []string
	for _, r := range results {
		if r.Project == project {
			conflicts, warnings = r.Conflicts, r.Warnings
		}
	}
	var msg string
	if len(conflicts) > 0 || len(warnings) > 0 {
		msg = conflictMessage(o.localDir(project), conflicts, warnings)
	}
	msg += indexSizeMessage(filepath.Join(o.localDir(project), IndexName))
	if msg == "" {
		return
	}
	emitContext(stdout, msg)
}

// Claude Code reads only this much of MEMORY.md at the start of a session; the
// rest is cut off. The limit on size counts characters, not bytes (a Japanese
// index of 26,686 characters and 40,633 bytes was reported as 25.5KB over a
// 24.4KB limit).
const (
	indexLineLimit = 200
	indexCharLimit = 25000
)

// indexSizeMessage warns once the index passes 80% of either limit, so that it
// can be tidied while there is still room. It returns "" when the index is
// small enough or cannot be read.
func indexSizeMessage(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := strings.TrimRight(string(data), "\n")
	lines := strings.Count(text, "\n") + 1
	chars := utf8.RuneCountInString(text)
	if lines*5 < indexLineLimit*4 && chars*5 < indexCharLimit*4 {
		return ""
	}
	return fmt.Sprintf("自動メモの索引 (%s) が %d 行・%d 文字あり、Claude Code が読み込む上限 (%d 行・%d 文字) の 8 割を超えています。"+
		"上限を超えた分は会話の最初に読み込まれません。ユーザに伝え、整理を提案してください"+
		" (1 行の要約を目印だけに短くする、終わった案件のメモを畳む、同じ分野のメモを 1 つのファイルに束ねる)。\n",
		path, lines, chars, indexLineLimit, indexCharLimit)
}

func conflictMessage(dir string, conflicts, warnings []string) string {
	var b strings.Builder
	if len(conflicts) > 0 {
		fmt.Fprintf(&b, "自動メモ (%s) を別の端末と同期したところ、統合が必要なものが残っています:\n", dir)
		for _, c := range conflicts {
			fmt.Fprintf(&b, "- %s\n", c)
		}
		b.WriteString(`<名前>.conflict-<端末>.md は、同じメモを別々の端末で違う内容に更新したときに、この端末側の内容を残したものです。` +
			`<名前>.md と読み比べて 1 つにまとめ、conflict のファイルを消してください。` +
			`"<名前> 2.md" は iCloud が作った複製なので同じように扱ってください。` +
			"MEMORY.md に同じファイルを指す行が複数あれば 1 行にしてください。" +
			"ユーザの最初の依頼に取りかかる前に済ませ、何をまとめたかを短く報告してください。\n")
	}
	if len(warnings) > 0 {
		b.WriteString("自動メモの同期で次の問題がありました。ユーザに伝えてください:\n")
		for _, w := range warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
	}
	return b.String()
}

func emitContext(w io.Writer, text string) {
	out := map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "SessionStart",
			"additionalContext": text,
		},
	}
	_ = json.NewEncoder(w).Encode(out)
}

// ManualRun syncs everything on request and prints what happened.
func ManualRun(o *Options, w io.Writer) error {
	results, err := o.SyncAll(false)
	if err != nil {
		return err
	}
	verb := ""
	if o.DryRun {
		verb = " (dry run)"
	}
	fmt.Fprintf(w, "shared: %s%s\n", o.SharedDir, verb)
	if len(results) == 0 {
		fmt.Fprintln(w, "nothing to do")
	}
	for _, r := range results {
		fmt.Fprintf(w, "\n[%s]\n", r.Project)
		for _, a := range r.Actions {
			fmt.Fprintf(w, "  %s\n", a)
		}
		for _, c := range r.Conflicts {
			fmt.Fprintf(w, "  ! conflict: %s\n", c)
		}
		for _, x := range r.Warnings {
			fmt.Fprintf(w, "  ! warning: %s\n", x)
		}
	}
	return nil
}
