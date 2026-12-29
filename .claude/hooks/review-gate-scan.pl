#!/usr/bin/perl
# review-gate.sh 用の前処理。stdin のコマンド全文を処理して stdout に出す。
#   strip: heredoc本体と引用符内(複数行含む)を除去（メッセージ中の文言での誤検知を防ぐ）
#   wrap : heredoc本体のみ除去し引用符は空白化（bash -c 等ラッパー用。過検知側に倒す）
#   dir  : 実行ディレクトリ指定を "cd:<dir>" / "C:<dir>" で出力（引用符・空白入りパス対応、最後の指定を採用）。git commit / gh pr create より前だけを見る
#   dirpush: dir と同じだが git push より前だけを見る（main 上 push の判定用）
use strict; use warnings;
my $mode = shift // 'strip';
local $/;
my $s = <STDIN>;
$s = '' unless defined $s;

# 行継続(バックスラッシュ+改行)は1論理行に連結（`git commit \` の次行のオプションを見落とさない）
$s =~ s/\\\n/ /g;

# heredoc 本体を除去（here-string <<< は対象外）。マーカー行の残り($3)は保持して以降も走査する
$s =~ s/(?<!<)<<(?!<)-?[ \t]*(["']?)(\w+)\1([^\n]*)\n.*?\n[ \t]*\2[ \t]*(?:\n|\z)/$3\n/gs;

my $QUOTED = qr/"(?:[^"\\\$]|\\.|\$\((?:[^()"']|"[^"]*"|'[^']*')*\)|\$)*"|'[^']*'/;   # 左から順に1パスで処理。二重引用符内の $(...) は中の引用ごと1語にする(1段まで)

# コメントと引用符外の \' \" を先に除く。コメント内の ' が次の ' までの複数行を引用扱いにして、コマンドを消してしまうのを防ぐ
$s =~ s{($QUOTED)|(\\.)|(?<![^\s;&|()])#[^\n]*}{defined $1 ? $1 : defined $2 ? ($2 =~ /["']/ ? '' : $2) : ''}ge;

if ($mode eq 'dir' || $mode eq 'dirpush') {
  # 引用部分をプレースホルダ化 → コマンド構造だけで cd / git -C を探す → 値は復元（メッセージ中の cd 等を誤認しない）
  my @q;
  $s =~ s/($QUOTED)/push @q, $1; "\x01" . $#q . "\x01"/ge;
  my $unq = sub {
    my $t = shift;
    $t =~ s/\x01(\d+)\x01/$q[$1]/g;
    $t =~ s/^(["'])(.*)\1$/$2/s;
    $t;
  };
  my $ARG = qr/(?:\x01\d+\x01|[^\s;&|\x01])+/;   # user.name="A B" のように素の文字と引用が連結した語も1語
  # 対象コマンド(dir: git commit / gh pr create、dirpush: git push)より後ろの cd は実行前の作業ディレクトリに影響しないので無視する
  # （`git commit && cd /tmp` を誤って /tmp 判定しない）。マッチ末尾までは残すので `git -C dir commit` の -C は有効
  # 「コマンド位置」にあるものだけを対象にする（`echo git commit` の文字列に反応しない）
  my $CMDPOS = qr/(?:^|[;&|(`!{]|\$\(|\b(?:bash|sh|zsh)(?:\s+-[a-zA-Z]+)*\s+-[a-zA-Z]*c\s|\b(?:command|exec|xargs|env|sudo|time|nohup|nice|then|do|else|if|elif|while|until)\s|[A-Za-z_]\w*=\S*\s)\s*(?:[^\s;&|()\x01]*\/)?/m;
  my $GITPRE = qr/\bgit(?:\s+(?:-C\s+$ARG|-c\s+$ARG|--[^\s;&|]+|-[^\s;&|]+))*\s+/;
  my $TARGET = $mode eq 'dirpush'
    ? qr/${GITPRE}push(?![\w-])/
    : qr/${GITPRE}commit(?![\w-])|\bgh(?:\s+(?:-R\s+$ARG|-[^\s;&|]+))*\s+pr\s+(?:create|new)(?![\w-])/;
  my $target = '';
  if ($s =~ /$CMDPOS(?:$TARGET)/m) {   # review-gate.sh の境界 `([^A-Za-z0-9_-]|$)` と同じ（commit-graph 等に一致させず、`commit;` `commit\`` には一致）
    $target = substr($s, $-[0], $+[0] - $-[0]);
    $s = substr($s, 0, $+[0]);
  }
  my (@cds, $cc);
  # cd は出現順にすべて返す（シェル側で順に適用し、相対パスや $PWD を直前の cd 基準で解決する）
  # bash -c 'cd X && ...' は wrap 後に `bash -c  cd X` となるので、シェルの -c（-lc 等含む）の直後も cd の位置として扱う
  # （grep -c cd のような無関係な -c には反応しない）
  while ($s =~ /(?:^|[;&|(]|\b(?:bash|sh|zsh)(?:\s+-[a-zA-Z]+)*\s+-[a-zA-Z]*c\s)\s*cd\s+(?:--\s+)?($ARG)/gm) { push @cds, $unq->($1); }
  # git -C は対象コマンド自身のサブコマンドより前にあるものだけ（無関係な `git -C x status` や git commit -C HEAD は対象外）
  while ($target =~ /-C\s+($ARG)/g) { $cc = $unq->($1); }
  print "cd:$_\n" for @cds;
  print "C:$cc\n"  if defined $cc;
} elsif ($mode eq 'wrap') {
  $s =~ tr/"'/  /;
  print $s;
} else {
  # strip: 引用は除く。words: さらに空白を含まない引用は中身を残す（"HEAD:main" "-run" 等の引数）
  # どちらも二重引用符内の $(...) とバッククォートは実行されるので、中身を末尾の別の行に残す
  # （元の位置に展開すると、後ろの -a や --base がコマンド区間から切れる）
  my @subs;
  $s =~ s{($QUOTED)}{
    my $q = $1;
    my $in = substr($q, 1, -1);
    my $found = 0;
    if ($q =~ /^"/) {
      while ($q =~ /(?<!\\)(?:\$\(([^()]*)\)|`([^`]*)`)/g) { push @subs, $+; $found = 1; }
    }
    !$found && $mode eq 'words' && $in !~ /\s/ ? $in : '';
  }ge;
  print $s;
  print "\n$_\n" for @subs;
}
