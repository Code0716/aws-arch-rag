#!/bin/bash
# AIレビュー未実施の git commit / gh pr create を deny する PreToolUse フック。
# 仕組み: 対象diffのハッシュ印($(git rev-parse --git-common-dir)/review-gate/<hash>)が無ければ拒否。
# 印は skill review-gate が、レビュー指摘ゼロ確認後に `review-gate.sh mark` で付ける。
# 使い方(skill用): review-gate.sh mark|hash commit|commit-all|pr
EMPTY_HASH="e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

state_dir() { echo "$(cd "$(git rev-parse --git-common-dir)" && pwd)/review-gate"; }

# 対象diffの git diff 引数を DIFF_ARGS に設定する。失敗(base不明など)は非0を返す。
diff_args() { # $1=commit|commit-all|pr
  local base mb
  case "$1" in
    commit)     DIFF_ARGS=(--cached) ;;
    commit-all)
      # 初回コミット(HEADなし)は空treeとの差分
      if git rev-parse -q --verify HEAD >/dev/null 2>&1; then DIFF_ARGS=(HEAD)
      else DIFF_ARGS=(4b825dc642cb6eb9a060e54bf8d69288fbee4904); fi ;;
    pr)
      base=$(git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null || echo origin/main)
      if [ -n "$PR_BASE" ]; then   # gh pr create --base/-B 指定を反映
        base="origin/$PR_BASE"
        # origin/ 付き指定(origin/main)は、同名ブランチ origin/origin/main が実在しない場合のみ origin/ を剥がす
        if [ "${PR_BASE#origin/}" != "$PR_BASE" ] && ! git rev-parse -q --verify "refs/remotes/$base" >/dev/null 2>&1; then
          base="origin/${PR_BASE#origin/}"
        fi
      fi
      mb=$(git merge-base "$base" HEAD 2>/dev/null) || return 1
      DIFF_ARGS=("$mb"..HEAD) ;;
    *) return 1 ;;
  esac
}

# 失敗(base不明など)は非0を返す。パイプ内returnで握り潰されないよう先に変数へ取る。
diff_hash() { # $1=commit|commit-all|pr
  local out
  diff_args "$1" || return 1
  out=$(git diff "${DIFF_ARGS[@]}") || return 1
  printf '%s' "$out" | shasum -a 256 | cut -d' ' -f1
}

# レビュー記録(JSONL)。印と同じく .git 配下に置き、コミット対象外
log_file() { echo "$(state_dir)/log.jsonl"; }

# --- skill 用サブコマンド ---
if [ "$1" = "hash" ] || [ "$1" = "mark" ]; then
  sub=$1; kind=${2:-commit}
  usage() { echo "使い方: review-gate.sh $sub <commit|commit-all|pr> [--findings N --important N --fixed N --dismissed N --rounds N]" >&2; exit 1; }
  case "$kind" in commit|commit-all|pr) ;; *) usage ;; esac
  [ $# -ge 2 ] && shift 2 || shift $#
  findings=""; important=""; fixed=""; dismissed=""; rounds=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --findings|--important|--fixed|--dismissed|--rounds)
        { [ $# -ge 2 ] && [[ "$2" =~ ^[0-9]+$ ]]; } || { echo "$1 には0以上の整数を指定してください" >&2; exit 1; }
        printf -v "${1#--}" '%s' "$((10#$2))"; shift 2 ;;
      *) usage ;;
    esac
  done
  if [ "$sub" = mark ]; then
    # 件数の整合性チェック: 全指摘を「修正」か「見送り(誤検知・対応不要)」に振り分けてから印を付ける
    if [ -n "$findings" ]; then
      important=${important:-0}; fixed=${fixed:-0}; dismissed=${dismissed:-0}; rounds=${rounds:-1}
      [ "$important" -le "$findings" ] || { echo "--important($important) が --findings($findings) を超えています" >&2; exit 1; }
      [ $((fixed + dismissed)) -eq "$findings" ] || { echo "--fixed($fixed) + --dismissed($dismissed) が --findings($findings) と一致しません。未対応の指摘を残したまま印は付けられません" >&2; exit 1; }
      [ "$rounds" -ge 1 ] || { echo "--rounds は1以上を指定してください" >&2; exit 1; }
    elif [ -n "$important$fixed$dismissed$rounds" ]; then
      echo "件数を記録する場合は --findings も指定してください" >&2; exit 1
    else
      echo "注意: 件数(--findings 等)が未指定のため、レビュー記録は件数なしで残します" >&2
    fi
  fi
  h=$(diff_hash "$kind") || { echo "diff取得に失敗(baseブランチ不明?)。git fetch origin を試してください" >&2; exit 1; }
  if [ "$sub" = "hash" ]; then echo "$h"; exit 0; fi
  [ "$h" != "$EMPTY_HASH" ] || { echo "対象の diff が空です。git add 後か、正しい種別(commit / commit-all / pr)で mark してください" >&2; exit 1; }
  d=$(state_dir); mkdir -p "$d"; date +%FT%T > "$d/$h"
  if command -v jq >/dev/null 2>&1; then
    diff_args "$kind"
    read -r nfiles nadd ndel < <(git diff --numstat "${DIFF_ARGS[@]}" | awk '{f++; if ($1 != "-") {a += $1; d += $2}} END {printf "%d %d %d\n", f, a, d}')
    jq -cn --arg ts "$(date +%FT%T%z)" --arg kind "$kind" --arg hash "$h" \
      --arg branch "$(git rev-parse --abbrev-ref HEAD 2>/dev/null)" \
      --argjson files "${nfiles:-0}" --argjson added "${nadd:-0}" --argjson deleted "${ndel:-0}" \
      --arg findings "$findings" --arg important "$important" --arg fixed "$fixed" \
      --arg dismissed "$dismissed" --arg rounds "$rounds" '
      def num: if . == "" then null else tonumber end;
      {ts: $ts, kind: $kind, hash: $hash, branch: $branch,
       files: $files, added: $added, deleted: $deleted,
       findings: ($findings | num), important: ($important | num), fixed: ($fixed | num),
       dismissed: ($dismissed | num), rounds: ($rounds | num)}' >> "$(log_file)" \
      || echo "注意: レビュー記録の書き込みに失敗しました(印は付与済み)" >&2
  else
    echo "注意: jq が無いためレビュー記録は残しません(印は付与済み)" >&2
  fi
  echo "marked $h"
  exit 0
fi

# レビュー記録の集計: review-gate.sh stats [YYYY-MM-DD(この日以降)]
if [ "$1" = "stats" ]; then
  command -v jq >/dev/null 2>&1 || { echo "stats には jq が必要です" >&2; exit 1; }
  git rev-parse --git-dir >/dev/null 2>&1 || { echo "git リポジトリ内で実行してください" >&2; exit 1; }
  since=${2:-}
  if [ -n "$since" ] && ! [[ "$since" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]; then
    echo "日付は YYYY-MM-DD で指定してください" >&2; exit 1
  fi
  f=$(log_file)
  [ -s "$f" ] || { echo "レビュー記録がまだありません($f)"; exit 0; }
  jq -rs --arg since "$since" '
    def pct(a; b): if b == 0 then "-" else "\((a * 1000 / b | round) / 10)%" end;
    def avg(a; b): if b == 0 then "-" else "\((a * 10 / b | round) / 10)" end;
    def total(f): map(f // 0) | add // 0;
    # 同じ diff・同じ種別に印を付け直した場合は最後の記録だけを数える
    (group_by([.hash, .kind]) | map(last) | sort_by(.ts))
    | map(select($since == "" or .ts[0:10] >= $since)) as $all
    | ($all | map(select(.findings != null))) as $r
    | ($r | total(.findings)) as $fd
    | if ($all | length) == 0 then "対象期間のレビュー記録はありません"
      else
      [ "期間: \($all[0].ts[0:10]) 〜 \($all[-1].ts[0:10])",
        "レビュー: \($all | length) 件（commit \($all | map(select(.kind != "pr")) | length) / pr \($all | map(select(.kind == "pr")) | length)、件数記録あり \($r | length) 件）",
        "ラウンド: 合計 \($r | total(.rounds))（平均 \(avg($r | total(.rounds); $r | length)) 回/件）",
        "指摘: 合計 \($fd)（important \($r | total(.important))、1件あたり平均 \(avg($fd; $r | length))）",
        "  修正: \($r | total(.fixed))（採用率 \(pct($r | total(.fixed); $fd))）",
        "  見送り(誤検知・対応不要): \($r | total(.dismissed))（\(pct($r | total(.dismissed); $fd))）",
        "指摘ゼロで通過: \($r | map(select(.findings == 0)) | length) 件",
        "対象diff: 平均 \(avg($all | total(.files); $all | length)) ファイル、+\(avg($all | total(.added); $all | length)) / -\(avg($all | total(.deleted); $all | length)) 行"
      ] | join("\n")
      end' "$f"
  exit 0
fi

# --- フック本体 ---
PR_BASE=""   # 環境変数の PR_BASE はフックでは使わない（mark 時の手動指定専用）
deny() {
  if command -v jq >/dev/null 2>&1; then
    jq -n --arg r "$1" '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$r}}'
  else
    printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"review-gate: %s"}}\n' "$1"
  fi
  exit 0
}

input=$(cat)
[ -z "$input" ] && exit 0
# 依存コマンドが無い場合、git/gh を含まない無関係なBash呼び出しまで止めないよう素通しにする
command -v jq >/dev/null 2>&1 || {
  # jq が無い場合は "command" の値だけを取り出して判定する（cwd や transcript_path 中の `/git/` 等で全 Bash を拒否しない）。
  # 取り出せなければ入力全体で判定（fail closed 側）。生JSON上の改行は文字列 \n なので、\n \t \r は空白に直す
  raw=$(printf '%s' "$input" | sed -nE 's/.*"command" *: *"(([^"\\]|\\.)*)".*/\1/p' | head -1)
  [ -z "$raw" ] && raw="$input"
  printf '%s' "$raw" | sed 's/\\[ntr]/ /g' | grep -Eq '(^|[^A-Za-z0-9_])(git|gh)([^A-Za-z0-9_]|$)' || exit 0
  deny "jq が無いためレビューゲートを評価できません。jq をインストールしてください。"
}
cmd=$(printf '%s' "$input" | jq -r '.tool_input.command // empty' 2>/dev/null)
[ -z "$cmd" ] && exit 0

command -v perl >/dev/null 2>&1 || {
  printf '%s' "$cmd" | grep -Eq '(^|[^A-Za-z0-9_])(git|gh)([^A-Za-z0-9_]|$)' || exit 0
  deny "perl が無いためレビューゲートを評価できません。"
}
SCAN_PL="$(dirname "$0")/review-gate-scan.pl"
[ -r "$SCAN_PL" ] || deny "review-gate-scan.pl が見つからないためレビューゲートを評価できません。"

# 判定用: heredoc本体と引用符内(複数行含む)を除去（メッセージ中の文言での誤検知を防ぐ）
scan=$(printf '%s\n' "$cmd" | perl "$SCAN_PL" strip) || deny "コマンドの解析に失敗しました。"
# bash -c / eval 等のラッパー経由は引用符内が本体なので、除去せず引用符を空白化して走査(過検知側に倒す)。
# 判定は引用符除去後の文字列で行う（コミットメッセージ中の語に反応しない）
if printf '%s' "$scan" | grep -Eq '(^|[;&|( ])(bash|sh|zsh)( +-[a-zA-Z]+)* +-[a-zA-Z]*c( |$)|(^|[;&|( ])eval( |$)'; then
  scan=$(printf '%s\n' "$cmd" | perl "$SCAN_PL" wrap) || deny "コマンドの解析に失敗しました。"
  wrapped=1
fi
# 2>&1 や &> の & を区切りと誤認して、後ろのオプションを見落とさないようにする
scan=$(printf '%s' "$scan" | sed -E 's/[0-9]*>&[0-9-]+//g; s/&>/>/g')

PRE='(^|[;&|(`!]|\$\(|command +|exec +|xargs +|(bash|sh|zsh)( +-[a-zA-Z]+)* +-[a-zA-Z]*c +|env +|sudo +|time +|nohup +|nice +|then +|do +|else +|if +|elif +|while +|until +|[A-Za-z_][A-Za-z0-9_]*=[^ ]* +) *([^ ;&|()]*/)?'
GITOPT='( +(-C +[^ ]+|-[^ ]+|[^ -][^ ]*=[^ ]*))*'
kind=""; has_commit=0; has_pr=0; has_push=0
# サブコマンド直後の境界は「英数字・_・- 以外か行末」（`git commit;git push` / `commit-graph` の両方を正しく扱う。review-gate-scan.pl と同じ境界）
B='([^A-Za-z0-9_-]|$)'
echo "$scan" | grep -Eq "${PRE}git${GITOPT} +commit${B}" && { kind=commit; has_commit=1; }
echo "$scan" | grep -Eq "${PRE}gh( +(-R +[^ ]+|-[^ ]+))* +pr +(create|new)${B}" && { kind=pr; has_pr=1; }
echo "$scan" | grep -Eq "${PRE}git${GITOPT} +push${B}" && has_push=1
[ -z "$kind" ] && [ "$has_push" = 0 ] && exit 0
# commit と PR作成の連結は、PR判定時点で新コミットが存在しないため分離させる
[ "$has_commit$has_pr" = 11 ] && \
  deny "git commit と gh pr create を同一コマンドに連結しないでください。commit を先に実行し、PR 用に再度レビューしてから gh pr create してください。"

if [ "$kind" = commit ]; then
  # index を変える操作と commit の連結は、フック時点のdiffが実際とズレるので分離させる
  echo "$scan" | grep -Eq "${PRE}git${GITOPT} +(add|stage|rm|mv|apply|reset|restore|update-index|stash|checkout|merge|cherry-pick|revert|pull|switch|rebase)${B}" && \
    deny "git add / rm / reset / checkout / merge などと git commit を同一コマンドに連結しないでください。先に実行し、review-gate skill でレビュー後に commit してください。"
  # オプション判定は `git ... commit` と同じコマンド区間だけを見る（ls -la 等の無関係な -a を拾わない）
  seg=$(echo "$scan" | grep -Eo "git${GITOPT} +commit[^;&|]*" | head -1)
  # 短いオプションは、引数を取らないもの(apsvnqezio)が並ぶ範囲だけを見る（-mtodo の本文を -o と誤認しない）
  echo "$seg" | grep -Eq ' (--only|--include|-[apsvnqez]*[io][a-zA-Z]*)([ )`<>]|$)' && \
    deny "git commit --only/-o / --include/-i は対象diffを特定できないため使えません。git add 後に通常の git commit か -a を使ってください。"
  echo "$seg" | grep -Eq ' (-[psvnqez]*a[a-zA-Z]*|--all)([ )`<>]|$)' && kind=commit-all
fi

# 実行ディレクトリ: `cd <dir>` と `git -C <dir>` を反映（引用符・空白入りパス対応）。
# bash -c "cd X && git commit" のようなラッパー内の cd も拾うため、ラッパー時は引用符を空白化済みの $scan から抽出する
scan_dirs() { # $1=dir|dirpush
  if [ -n "$wrapped" ]; then printf '%s\n' "$scan" | perl "$SCAN_PL" "$1"; else printf '%s\n' "$cmd" | perl "$SCAN_PL" "$1"; fi
}
# scan_dirs の出力を順に cd する。入れなければ 1 を返す（入れなかったパスは $dir に残る）
apply_dirs() {
  local line
  moved=""
  while IFS= read -r line; do
    [ -z "$line" ] && continue
    dir="${line#*:}"; dir="${dir/#\~/$HOME}"
    # 解決できるのは $HOME / ${HOME} / $PWD / ${PWD} のみ（変数名の途中は置換しない: $HOME_X は未解決）。
    # $PWD は直前までの cd を適用した現在のディレクトリ基準。それ以外の変数・コマンド置換は cd 失敗扱い
    dir=$(printf '%s' "$dir" | H="$HOME" P="$PWD" perl -pe 's/\$\{HOME\}/$ENV{H}/g; s/\$HOME(?![A-Za-z0-9_])/$ENV{H}/g; s/\$\{PWD\}/$ENV{P}/g; s/\$PWD(?![A-Za-z0-9_])/$ENV{P}/g')
    cd "$dir" 2>/dev/null || return 1
    moved=1
  done <<< "$1"
  return 0
}

# 既定ブランチ(main)上での push は refspec の書き方に関係なく拒否する。
# settings.json の deny は `git push` 単体や `git push origin HEAD` を止められないため、push 時点のディレクトリの現在ブランチで判定する。
# commit/PR 用のディレクトリ解決とは別に、サブシェル内で `git push` より前の cd / -C だけを適用する。
# 入れないディレクトリや git 管理外では判定しない（この判定は fail open。commit/PR のゲートは従来どおり fail closed）
if [ "$has_push" = 1 ]; then
  # 宛先に main を指定した push（HEAD:refs/heads/main 等）と、同じコマンドで main に切り替えてからの push も拒否する
  # 引用符付きの refspec も見えるように、空白を含まない引用は中身を残した文字列で判定する
  # bash -c 等のラッパーは引用符内が本体なので、引用符を空白化済みの $scan をそのまま使う
  if [ -n "$wrapped" ]; then words=$scan
  else words=$(printf '%s\n' "$cmd" | perl "$SCAN_PL" words) || deny "コマンドの解析に失敗しました。"; fi
  words=$(printf '%s' "$words" | sed -E 's/[0-9]*>&[0-9-]+//g; s/&>/>/g')
  echo "$words" | grep -Eo "git${GITOPT} +push[^;&|]*" | sed -E 's/^.* push//' | grep -Eq '[ :+]((refs/)?heads/)?main([ )`<>]|$)| --(all|mirror|branches)([ )`<>]|$)' && \
    deny "main を宛先にした git push（--all / --mirror を含む）は禁止です。main への反映は PR 経由にしてください。"
  # 切り替えは最初の push より前だけを見る（push の後で main に戻るのは止めない）
  printf '%s' "$words" | tr '\n' ';' | sed -E 's/ push([^A-Za-z0-9_-].*|$)/ push/' | grep -Eq "${PRE}git${GITOPT} +(switch|checkout)( +-[^ ;&|]+)* +main([ ;&|)]|$)" && \
    deny "main への切り替えと git push を同一コマンドに連結しないでください。"
  pdirs=$(scan_dirs dirpush) || deny "コマンドの解析に失敗しました。"
  push_ng=$(
    apply_dirs "$pdirs" || exit 0
    git rev-parse --git-dir >/dev/null 2>&1 || exit 0
    cur=$(git symbolic-ref -q --short HEAD 2>/dev/null)
    def=$(git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null); def=${def#origin/}
    if [ -n "$cur" ] && { [ "$cur" = "${def:-main}" ] || [ "$cur" = main ]; }; then echo "$cur"; fi
  )
  [ -n "$push_ng" ] && deny "既定ブランチ($push_ng)上での git push は禁止です。作業ブランチを切ってから push してください（main への反映は PR 経由）。ブランチの作成と push は別のコマンドに分けてください。"
fi
[ -z "$kind" ] && exit 0

# commit / PR の対象ディレクトリ。入れなければ fail closed
dirs=$(scan_dirs dir) || deny "コマンドの解析に失敗しました。"
apply_dirs "$dirs" || deny "対象ディレクトリ($dir)に入れず、レビュー対象を特定できません。"
if ! git rev-parse --git-dir >/dev/null 2>&1; then
  # cd/-C した先が git 管理外なら、別リポジトリ扱いにせず拒否（(cd /tmp && ..); git commit 等の誤認含め fail closed）
  [ -n "$moved" ] && deny "cd / -C 先($dir)が git リポジトリではなく、レビュー対象を特定できません。cd を別コマンドに分けてから実行してください。"
  exit 0
fi
if [ "$kind" = pr ]; then
  # 本文・タイトル中の -B 等に引きずられないよう、まず引用符除去後のコマンド本体から取り、無ければ引用符付き指定のみ生コマンドから取る
  # オプションは gh pr create の区間だけから取る（後続の grep -B などを拾わない）
  prseg=$(echo "$scan" | grep -Eo "gh( +(-R +[^ ]+|-[^ ]+))* +pr +(create|new)[^;&|]*" | head -1)
  echo "$prseg" | grep -Eq ' (--head([ =]|$)|-H)' && \
    deny "gh pr create --head / -H はレビュー対象を特定できないため使えません。対象ブランチに checkout してから実行してください。"
  PR_BASE=$(echo "$prseg" | sed -nE 's/.* (--base|-B)[ =]([A-Za-z0-9._\/-]+).*/\2/p' | head -1)
  [ -z "$PR_BASE" ] && PR_BASE=$(echo "$cmd" | sed -nE "s/.* (--base|-B)[ =][\"']([A-Za-z0-9._\/-]+)[\"'].*/\2/p" | head -1)
  echo "$PR_BASE" | grep -Eq '^[A-Za-z0-9._/-]*$' || PR_BASE=""
fi

h=$(diff_hash "$kind") || deny "PR の base ブランチ(origin/HEAD か origin/main)が解決できず、レビュー対象diffを特定できません。git fetch origin 後に再実行してください。"
[ "$h" != "$EMPTY_HASH" ] && [ -e "$(state_dir)/$h" ] && exit 0
# 空diff(amendのメッセージ変更等。PRはbase差分なし)はレビュー対象なし。
# ただし commit で index が空なのに未ステージ変更がある場合は、`git commit <path>` で未レビュー内容が入り得るので拒否
if [ "$h" = "$EMPTY_HASH" ]; then
  # --amend(メッセージ修正)/--allow-empty は index 以外を取り込まないので対象外
  if [ "$kind" = commit ] && ! echo "$seg" | grep -Eq -- '--amend|--allow-empty' && ! git diff --quiet 2>/dev/null; then
    deny "ステージ済みの変更が無いのに未ステージの変更があります（git commit <path> 等で未レビュー内容が入る恐れ）。git add 後に review-gate skill でレビューし、素の git commit を実行してください。"
  fi
  # commit -a は、同じコマンド内で先にファイルを変えると未レビューの内容が入る。空 diff のままでは通さない
  if [ "$kind" = commit-all ] && ! echo "$seg" | grep -Eq -- '--amend|--allow-empty'; then
    deny "commit -a の対象がまだありません。ファイルの変更と git commit は別のコマンドに分け、git add と review-gate skill のレビュー後に commit してください。"
  fi
  exit 0
fi
deny "AIレビュー未実施です（${kind} の diff にレビュー済みの印がありません）。Skill review-gate を実行し、レビュー指摘を解消して印を付けてから再実行してください。レビュー後にdiffを変更した場合は再レビューが必要です。"
