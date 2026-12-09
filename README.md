# claude-code-hooks

<img src="docs/icon.png" alt="claude-code-hooks-notify のアイコン" width="120" align="right">

Claude Code での会話やツール操作を Obsidian ノートに自動記録するための Go バイナリ。9つのサブコマンドで構成される。

- **`claude-code-hooks save`** — Claude Code のフックから呼び出され、イベントをノートに追記する
- **`claude-code-hooks open`** — セッションのノートを Obsidian で開く（引数なしで現在のセッション）
- **`claude-code-hooks backfill`** — 既存ノートに session リンクをバックフィルする
- **`claude-code-hooks setup`** — フック設定を `~/.claude/settings.json` に適用する
- **`claude-code-hooks notify`** — macOS 通知を表示するヘルパー（クリックで kitty のウィンドウを前面化。フォーカス検出対応）
- **`claude-code-hooks stamp`** — kitty のウィンドウにセッション ID を刻み、kitty を終了した後にレイアウトを復元できるようにする
- **`claude-code-hooks memory-sync`** — 自動メモを共有ディレクトリと同期し、複数の端末で同じメモを使えるようにする
- **`claude-code-hooks gh-guard`** — `gh` が保護対象ホストに書き込む前に確認プロンプトを強制する
- **`claude-code-hooks completion`** — シェル補完スクリプトを出力する（Bash / Zsh / Fish 対応）

## インストール

```bash
brew tap delphinus/claude-code-hooks
brew install claude-code-hooks
claude-code-hooks setup
```

開発版（HEAD）をインストールする場合:

```bash
brew install --HEAD claude-code-hooks
```

## 使い方

### claude-code-hooks setup

hooks.json の内容を `~/.claude/settings.json` の `hooks` キーにマージする。`env` や `model` など端末固有の設定はそのまま保持される。

```bash
# 差分を確認（適用しない）
claude-code-hooks setup --diff

# hooks を適用
claude-code-hooks setup
```

### claude-code-hooks save

Claude Code の各フックイベントに応じて、セッションごとに1つの Obsidian ノート（`.md`）を作成し、時系列でイベントを追記していく。

#### 対応イベントと記録内容

| フックイベント     | 記録内容                                   |
| ------------------ | ------------------------------------------ |
| `UserPromptSubmit` | ユーザーの入力テキスト（`## User` 見出し） |
| `Stop`             | アシスタントの応答（`## Assistant` 見出し）  |
| `PostToolUse`      | ツール使用（下記参照）                     |
| `SessionEnd`       | Haiku で要約を生成しフロントマターの後に挿入。終了時刻を記録（下記） |

#### PostToolUse で記録するツール

| ツール名        | 記録形式                                            | 備考                                             |
| --------------- | --------------------------------------------------- | ------------------------------------------------ |
| `Bash`          | `> [!terminal]- description (HH:MM:SS)` + コード   | ブロックリストに該当するコマンドはスキップ        |
| `EnterPlanMode` | `> [!plan] Entering Plan Mode (HH:MM:SS)`           | related リンクの追加も試みる                       |
| `ExitPlanMode`  | `> [!plan]- タイトル (HH:MM:SS)` + プラン全文       | プランの先頭行をタイトルに使用                   |
| `Edit`          | `> [!file] Edit: path (HH:MM:SS)`                   | ファイルパスのみ（内容は記録しない）             |
| `Write`         | `> [!file] Write: path (HH:MM:SS)`                  | 同上                                             |

#### Bash コマンドのフィルタリング

ブロックリスト方式。以下のコマンドは探索用としてスキップする:

`ls`, `cat`, `head`, `tail`, `wc`, `file`, `stat`, `which`, `where`, `type`, `echo`, `printf`, `pwd`, `cd`, `test`, `true`, `false`, `grep`, `rg`, `find`, `diff`, `sort`, `uniq`, `tr`, `cut`, `mkdir`, `rmdir`, `rm`, `cp`, `mv`, `ln`, `chmod`, `chown`, `touch`, `basename`, `dirname`, `realpath`, `readlink`, `tree`, `du`, `df`, `less`, `more`, `xargs`, `tee`, `whoami`, `hostname`, `date`, `uname`, `env`, `set`, `export`, `alias`, `id`, `jq`

パイプやチェインで繋がったコマンドは、1つでも記録対象があれば全体を記録する。

#### セッションの開始・終了時刻

各ノートには開始時刻に加えて終了時刻が記録される。勤怠・稼働時間の集計に使える。

- **開始** = ファイル名 / frontmatter `date`（最初のユーザープロンプト = ノート作成時刻）。
- **終了** = frontmatter `ended`。`SessionEnd` 時に、本文中で**最後に時刻が付いた記録** (`## 🤖 Assistant (HH:MM:SS)` の見出しと、`> [!question] User (HH:MM:SS)` や `> [!terminal]- … (HH:MM:SS)` などの callout の見出し) の時刻を記録する (= 最終アクティビティ)。セッションを開いたまま放置して閉じた場合のアイドル時間を含めないため、実作業の終わりに一致する。cwd を変えて分かれたノートには Assistant の見出しが無く callout だけのことがあるので、callout も数える。時刻には日付が無いので、`SessionEnd` で渡されるトランスクリプト (`transcript_path`) から、時:分が同じ記録を探して日付を決める。1 日以上空けて再開したセッションもこれで正しい日付になる。トランスクリプトが読めないときは、`date` から順にたどり、時刻が戻るたびに日付を 1 日繰り上げる (1 日以上の空白は扱えない)。時刻の付いた記録が 1 つも無い場合のみ実時刻 (`time.Now()`) を使う。
- 要約コールアウト `> [!summary]` の先頭にも、人間可読の `⏱ HH:MM–HH:MM (Xh Ym)`（日跨ぎは `(+1d)`）を 1 行表示する。

```yaml
date: 2026-06-29T11:28:00
ended: 2026-06-29T18:02:33
```

#### 再開セッションのリンク

`claude -r` でセッションを再開した場合、同じ `session_id` の既存ノートを自動検出し、新しいノートにリンクを追加する。

- **frontmatter** に `related` フィールドとして `[[ファイル名]]` のリストを追加
- **本文** に `> [!link] Previous Sessions` コールアウトとして wiki-link を追加

#### ノートのファイル名規則

```
<プロジェクト>/YYYYMMDD-HHMMSS-SSID-タイトル.md
```

- プロジェクト: cwd を含む git リポジトリのルート名（リポジトリ外なら cwd 自身の名前）
- `SSID`: セッション ID の先頭4文字
- タイトル: 最初のユーザープロンプトの先頭50文字から生成

隠しディレクトリで起動した場合、プロジェクト名の先頭のドットは `dot-` に置き換える（`~/claude-scratch/.claude` → `dot-claude/`）。Obsidian はドット始まりのフォルダを vault の index から除外するため、そのままの名前で保存すると検索にもファイルエクスプローラにも出てこなくなる。

### claude-code-hooks open

セッションのノートを Obsidian で開く。セッション開始時の自動オープンは既定で無効 (`CLAUDE_OBSIDIAN_AUTO_OPEN` 参照) なので、見たいときにこのコマンドで開く。Advanced URI プラグインがあれば新しいタブで開く。

```bash
# 現在のセッションのノートを開く（実行した cwd に一致する最新ノート → 同一リポジトリ → 全体の最新）
claude-code-hooks open

# 最近のセッションノートを JSON で列挙（既定 20 件）
claude-code-hooks open --list 20

# セッション ID（完全 / 先頭一致）で開く
claude-code-hooks open <session-id>

# ノートのパスを直接指定して開く
claude-code-hooks open path/to/note.md
```

Claude Code から対話的に開きたい場合は `open-session-note` スキルを使う。

### claude-code-hooks backfill

既存の Obsidian ノートに対して、同じ `session_id` を持つノート間の `related` リンクをバックフィルする。何度実行しても安全（冪等）。

```bash
# 変更内容のプレビュー（ファイルは変更しない）
claude-code-hooks backfill --dry-run

# 実行
claude-code-hooks backfill
```

### claude-code-hooks notify

macOS の通知を表示する。kitty 使用時は、通知元のウィンドウをいま実際に見ている場合は通知を抑制する。

```bash
claude-code-hooks notify 'タイトル' 'メッセージ'
```

kitty 内で実行され、かつネイティブヘルパー `claude-code-hooks-notify` が入っている場合は、**クリックすると通知元のウィンドウ（＝そのタブ）が前面化する**クリック可能な通知を出す。ヘルパーが無い環境や kitty 以外の端末では、従来どおり `osascript` によるプレーンな通知にフォールバックする（通知自体は必ず出る）。

通知のサブタイトルには**通知元のタブ**を `<タブ番号>: <タブタイトル>` の形式で載せる（例: `4: ⠂ 通知にタブ番号とタイトルを表示`）。タブ番号・タイトルはタブバーの表示に合わせてあるので、複数タブで Claude Code を走らせていてもどのセッションからの通知か一目で分かる。タイトルが 40 文字を超える場合は末尾を `…` で省略する。

- 初回の通知時に通知の許可を求められる。許可するまで通知は出ない（システム設定 > 通知 > claude-code-hooks-notify）。
- クリック挙動は URL スキームでも叩ける（動作確認用）:

  ```bash
  open "claude-code-hooks://activate?pane=$KITTY_WINDOW_ID&sock=$KITTY_LISTEN_ON"
  ```

  以前の通知が載せていた `term` パラメータは無視する。

#### 仕組み

macOS の `osascript` の `display notification` はクリック時に任意のアクションを実行できない。そこでクリック可能な通知は、`UserNotifications`（`UNUserNotificationCenter`）を使う署名済みの `.app`（`claude-code-hooks-notify`、Formula が Go バイナリと一緒に配置する）が担う。通知には kitty のウィンドウ ID とソケットを `userInfo` として載せ、クリック時にそれを読んで前面化のコマンドを実行する。ヘルパープロセスが終了した後にクリックされても、LaunchServices がバンドルを再起動して処理するため、フックのプロセスを生かし続ける必要はない。

クリック時は `kitten @ focus-window --match id:<N>` → `open -a kitty` を実行し、ソケットは `KITTY_LISTEN_ON` で子プロセスへ渡す。ウィンドウ ID は整数のみ許可する（シェルインジェクション防止）。ソケットはコマンド文字列に直書きしない。前面化に失敗しても `;` 区切りで kitty 自体は前面化する。

サブタイトルとフォーカス判定は `kitten @ ls` 一回で済む。タブタイトルはそのまま取れ、タブ番号は OS ウィンドウ内の並び順（`goto_tab` と同じ数え方）。OS ウィンドウの `is_focused` が「kitty が最前面か」を含んでいるので、フォーカス判定に別途フロントモストのプロセスを調べる必要がない。解決に失敗した場合はサブタイトルを付けず、通知は抑制せずに出す。

### claude-code-hooks memory-sync

Claude Code の自動メモ (`~/.claude/projects/<プロジェクト>/memory/`) を、`CLAUDE_MEMORY_SYNC_DIR` で指定した共有ディレクトリと双方向に同期する。共有ディレクトリを iCloud Drive などで同期しておけば、ある端末で書いたメモを別の端末の Claude Code が読み込む。`CLAUDE_MEMORY_SYNC_DIR` が未設定なら何もしない。

```bash
# 共有ディレクトリを作って指定する (例: Obsidian の vault の中)
mkdir -p "$HOME/Library/Mobile Documents/iCloud~md~obsidian/Documents/Notes/Claude Memory"
export CLAUDE_MEMORY_SYNC_DIR="$HOME/Library/Mobile Documents/iCloud~md~obsidian/Documents/Notes/Claude Memory"

claude-code-hooks memory-sync --dry-run   # 何が起きるかだけを表示する
claude-code-hooks memory-sync --now       # その場で同期して、したことを表示する
```

Claude Code が起動したフックにこの環境変数を渡すには、`~/.claude/settings.json` の `env` に書く。

#### いつ同期するか

| フックイベント | 動作 |
|---|---|
| `SessionStart` | すべてのプロジェクトを同期する。このセッションのプロジェクトに競合が残っていれば、Claude への追加の文脈として伝え、統合させる |
| `Stop` | 前回の同期から手元のメモが変わったプロジェクトだけを同期する。変わっていなければ共有ディレクトリを読みもしない |

共有ディレクトリ側の変更は `SessionStart` で取り込む。ほかの端末で書いたメモは、次にセッションを起動したときに届く。

`SessionStart` では、このセッションのプロジェクトの索引 (`MEMORY.md`) の大きさも見る。Claude Code は索引を 200 行・25,000 文字までしか読み込まないので、どちらかが 8 割 (160 行・20,000 文字) を超えたら Claude への追加の文脈として伝え、ユーザに整理を提案させる。複数の端末のメモが 1 つの索引に集まるので、端末ごとに使うよりも上限に届きやすい。

#### 同期のしかた

プロジェクトごとに「手元」「共有ディレクトリ」「前回の同期のときの状態 (端末ごとに `~/.cache/claude-obsidian/memory-sync/` に記録する)」の 3 つを比べる。

| 状態 | 動作 |
|---|---|
| 片方だけで追加・変更・削除された | もう片方へ反映する |
| 両方で違う内容に変更された | 共有ディレクトリ側の内容を元の名前で残し、手元の内容を `<名前>.conflict-<ホスト名>.md` として両方に置く |
| 片方で削除され、もう片方で変更された | 変更を残す |
| `MEMORY.md` が両方で変更された | 共有ディレクトリ側の行の後ろに、手元にしか無い行を足す |

プロジェクトを初めて同期するときは前回の状態が無いので、両方を合わせる動作になる。片方にしか無いファイルはもう片方へ写り、内容が違うファイルは競合になる。削除はしない。手元のメモはその前に `~/.local/share/claude-code-hooks/memory-backup/<日時>/` へ控える。

次のときは、削除を誤って広げないよう、そのプロジェクトの同期を止めて警告する。

- 前回は同期していたのに、共有ディレクトリのそのプロジェクトのディレクトリが無い、または空になっている
- 前回は同期していたのに、手元のメモのディレクトリが空になっている

`CLAUDE_MEMORY_SYNC_DIR` のディレクトリ自体が無いとき (iCloud Drive が使えないときなど) は、どのプロジェクトも同期しない。

プロジェクトのディレクトリ名は Claude Code が作業ディレクトリのパスから作るので、端末どうしでホームディレクトリのパスが同じでないと、同じプロジェクトとして扱われない。

#### シンボリックリンクにしない理由

メモのディレクトリを共有ディレクトリへのシンボリックリンクに置き換えれば同期は要らないが、Claude Code がリンクを解決し、メモのディレクトリの外への書き込みとみなして止める。共有先を permission で許可しても、`--add-dir` で作業ディレクトリに加えても同じだった。そのため、メモのディレクトリは普通のディレクトリのまま、中身を写す。

### claude-code-hooks gh-guard

PreToolUse フックとして Bash コマンドを検査し、`gh` が保護対象ホスト（既定は `github.com`）へ書き込もうとしているときだけ確認プロンプトを強制する。それ以外のときは何も出力せず、通常のパーミッション判定に委ねる。

Claude Code の auto mode はクラシファイアがツール呼び出しを黙って承認する。ローカルの作業ならそれでよいが、issue へのコメントや PR の作成は外向きの操作で、実行した瞬間に公開される。フックが返す `"ask"` は auto mode でも必ずプロンプトを出す（クラシファイアは deny はできるが、確認無しで通すことはできない）ので、この 1 点だけを人間の判断に戻すために使う。

社内の GitHub Enterprise など保護対象外のホストへの書き込みは素通りするため、日常の作業は中断されない。

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "if": "Bash(gh *)",
            "command": "claude-code-hooks gh-guard"
          }
        ]
      }
    ]
  }
}
```

#### 書き込みの判定

- `pr view` / `issue list` / `repo clone` のような読み取り専用のサブコマンドは通す
- `gh api` は `--method` が GET 以外、または `-f` / `-F` / `--input` でフィールドを渡している場合を書き込みとみなす
- `gh auth` / `gh config` / `gh browse` などリモートを変更しないコマンドは通す
- **表に無いサブコマンドは書き込み扱い**。gh 側にコマンドが増えたときに黙って素通りするより、確認が出るほうを既定にしている
- `a && gh ...` のようなコマンド連鎖や `$(gh ...)` のコマンド置換も検査する

#### ホストの判定

以下の順で最初に見つかったものを使う。gh 自身の解決順に合わせてある。

1. `--hostname`
2. コマンド行の `GH_HOST=` 代入
3. `--repo` に含まれるホスト（`HOST/OWNER/REPO` または URL 形式）
4. 環境変数 `GH_HOST`
5. 実行ディレクトリの `origin` リモート
6. 上のいずれも無ければ `github.com`

### claude-code-hooks completion

シェル補完スクリプトを出力する。Bash、Zsh、Fish に対応。

Homebrew でインストールした場合は補完が自動的にインストールされるため、手動設定は不要。

手動で設定する場合:

```bash
# Bash（~/.bashrc に追記）
eval "$(claude-code-hooks completion bash)"

# Zsh（~/.zshrc に追記）
eval "$(claude-code-hooks completion zsh)"

# Fish（~/.config/fish/config.fish に追記）
claude-code-hooks completion fish | source
```

## 環境変数

| 変数名 | 説明 |
|---|---|
| `CLAUDE_OBSIDIAN_VAULT` | Obsidian vault パスの上書き（デフォルト: iCloud 上の `Notes/Claude Code`） |
| `CLAUDE_OBSIDIAN_AUTO_OPEN` | セッション開始時にノートを Obsidian で自動で開く（既定は開かない。値が空でなければ有効化） |
| `CLAUDE_MEMORY_SYNC_DIR` | `memory-sync` が自動メモを同期する共有ディレクトリ（未設定なら同期しない） |
| `CLAUDE_GH_GUARD_HOSTS` | `gh-guard` が保護するホストをカンマ区切りで指定（既定: `github.com`） |

## 前提条件

- macOS + iCloud 同期の Obsidian vault（`~/Library/Mobile Documents/iCloud~md~obsidian/Documents/Notes/Claude Code/`）
- `claude` CLI（SessionEnd での要約生成に使用）

## リリース

バージョンは [Semantic Versioning](https://semver.org/) に従う。新しいバージョンをリリースするには:

```bash
git tag v2.x.x
git push origin v2.x.x
```

タグをプッシュすると GitHub Actions が自動的に以下を実行する:

1. GitHub Release を作成（リリースノートは自動生成）
2. リリースの tarball から sha256 を計算
3. `Formula/claude-code-hooks.rb` を新しいバージョンの URL と sha256 で更新
4. Formula の変更を `main` ブランチにコミット・プッシュ

リリース後は `brew upgrade claude-code-hooks` で更新できる。

## ファイル構成

```
~/.claude/
└── settings.json           # Claude Code の設定（端末固有、git 管理外）

~/.cache/claude-obsidian/
├── <session-id>            # セッションとノートの対応キャッシュ
└── memory-sync/
    └── <プロジェクト>.json   # 前回の自動メモの同期のときの状態

~/.local/share/claude-code-hooks/
└── memory-backup/          # 初回の同期の前に取った自動メモの控え
```
